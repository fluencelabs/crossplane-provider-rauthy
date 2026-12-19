package passwordpolicy_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	kube "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/rauthyconn"
)

// guardCase is another PasswordPolicy beside the one being written, "mine"
// in policyNamespace created at epoch, and whether mine is refused.
type guardCase struct {
	other   *v1alpha1.PasswordPolicy
	setup   func(h *harness, other *v1alpha1.PasswordPolicy)
	mine    func(h *harness, cr *v1alpha1.PasswordPolicy)
	deleted bool
	refused bool
}

// TestSingletonGuard: a PasswordPolicy does not write while another one
// manages the same Rauthy instance: the first to write keeps it, and of two
// that both wrote the older one does.
func TestSingletonGuard(t *testing.T) {
	t.Parallel()
	const hour = time.Hour
	recorded := func(h *harness, cr *v1alpha1.PasswordPolicy) { cr.Status.Backend = backendOf(t, h.f.srv.URL) }
	movedTo := func(name, path string) func(*harness, *v1alpha1.PasswordPolicy) {
		return func(h *harness, other *v1alpha1.PasswordPolicy) {
			recorded(h, other)
			if path != "" {
				mustCreate(t, h.kube, providerConfig(name, h.f.srv.URL+path))
			}
			other.Spec.ProviderConfigReference.Name = name
		}
	}
	cases := map[string]guardCase{
		"newer, records this backend": {other: newPolicy("rival", -hour), setup: recorded, refused: true},
		"older, records another backend": {
			other: newPolicy("rival", hour),
			setup: func(_ *harness, other *v1alpha1.PasswordPolicy) { other.Status.Backend = "sha256:elsewhere" },
		},
		"older, never wrote":                     {other: newPolicy("rival", hour)},
		"older, never wrote, while mine records": {other: newPolicy("rival", hour), mine: recorded},
		"older, being deleted, records this backend": {
			other: newPolicy("rival", hour),
			setup: func(h *harness, other *v1alpha1.PasswordPolicy) {
				recorded(h, other)
				other.Finalizers = []string{"finalizer.managedresource.crossplane.io"}
			},
			deleted: true,
		},
		"older, both record this backend": {
			other: newPolicy("rival", hour), setup: recorded, mine: recorded, refused: true,
		},
		"newer, both record this backend": {other: newPolicy("rival", -hour), setup: recorded, mine: recorded},
		"same age, earlier name, both record this backend": {
			other: newPolicy("a-rival", 0), setup: recorded, mine: recorded, refused: true,
		},
		"same age, later name, both record this backend": {
			other: newPolicy("z-rival", 0), setup: recorded, mine: recorded,
		},
		"older, records this backend, moved to another instance": {
			other: newPolicy("rival", hour), setup: movedTo("elsewhere", "/elsewhere"),
		},
		"older, records this backend, moved to a twin config of this instance": {
			other: newPolicy("rival", hour), setup: movedTo("twin", "/auth/v1/"), refused: true,
		},
		"older, records this backend, its config deleted": {
			other: newPolicy("rival", hour), setup: movedTo("missing", ""),
		},
		"older, records this backend, its config unreadable": {
			other: newPolicy("rival", hour),
			setup: func(h *harness, other *v1alpha1.PasswordPolicy) {
				movedTo("broken", "/auth/v1")(h, other)
				h.intercept(interceptor.Funcs{Get: func(
					ctx context.Context, c kube.WithWatch, key kube.ObjectKey, obj kube.Object, opts ...kube.GetOption,
				) error {
					if key.Name == "broken" {
						return errors.New("etcd is down")
					}
					return c.Get(ctx, key, obj, opts...)
				}})
			},
			refused: true,
		},
		"older, another namespace, records this backend": {
			other: newPolicy("rival", hour, func(cr *v1alpha1.PasswordPolicy) { cr.Namespace = "elsewhere" }),
			setup: recorded,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			checkGuard(t, tc)
		})
	}
}

func checkGuard(t *testing.T, tc guardCase) {
	t.Helper()
	h := newHarness(t)
	if tc.setup != nil {
		tc.setup(h, tc.other)
	}
	mustCreate(t, h.kube, tc.other)
	if tc.deleted {
		// The finalizer keeps it, with a deletion timestamp.
		if err := h.kube.Delete(t.Context(), tc.other); err != nil {
			t.Fatal(err)
		}
	}
	cr := newPolicy("mine", 0)
	if tc.mine != nil {
		tc.mine(h, cr)
	}
	err := h.update(t, cr)
	puts := h.f.count(http.MethodPut)
	if !tc.refused {
		if err != nil || puts != 1 {
			t.Fatalf("Update = %v with %d PUTs, want one write", err, puts)
		}
		return
	}
	wantErr(t, err, passwordpolicy.ErrSingleton)
	if puts != 0 {
		t.Errorf("%d PUTs, want none", puts)
	}
	// Whoever may see mine must not learn of a resource they may not read;
	// only the provider's log names it.
	key := kube.ObjectKeyFromObject(tc.other).String()
	if strings.Contains(err.Error(), tc.other.Name) {
		t.Errorf("error %q names the other PasswordPolicy", err)
	}
	if !h.log.logged("recorded-by", key) || !h.log.logged("refused", kube.ObjectKeyFromObject(cr).String()) {
		t.Errorf("the provider log %v does not name %s as the blocker of mine", h.log.entries, key)
	}
}

// TestSingletonGuardListFails: when the guard cannot list PasswordPolicies,
// nothing is written.
func TestSingletonGuardListFails(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.intercept(
		interceptor.Funcs{List: func(context.Context, kube.WithWatch, kube.ObjectList, ...kube.ListOption) error {
			return errors.New("etcd is down")
		}},
	)
	err := h.update(t, newPolicy("mine", 0))
	if err == nil || !strings.Contains(err.Error(), "cannot list PasswordPolicies") {
		t.Errorf("Update = %v, want it to say it cannot list PasswordPolicies", err)
	}
	if n := h.f.count(http.MethodPut); n != 0 {
		t.Errorf("%d PUTs, want none", n)
	}
}

// TestSingletonGuardOneWriter: of two PasswordPolicies that both record the
// same Rauthy instance, exactly one keeps writing, whichever is reconciled,
// for every way their age and name can order them.
func TestSingletonGuardOneWriter(t *testing.T) {
	t.Parallel()
	type id struct {
		name string
		age  time.Duration
	}
	pairs := map[string][2]id{
		"different age":                {{"b", time.Hour}, {"a", 0}},
		"same age":                     {{"a", 0}, {"b", 0}},
		"different age, name reversed": {{"z", time.Hour}, {"a", 0}},
	}
	for name, p := range pairs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			backend := backendOf(t, h.f.srv.URL)
			var objs [2]*v1alpha1.PasswordPolicy
			for i, o := range p {
				objs[i] = newPolicy(o.name, o.age, func(cr *v1alpha1.PasswordPolicy) { cr.Status.Backend = backend })
				mustCreate(t, h.kube, objs[i].DeepCopy())
			}
			var writers []string
			for _, cr := range objs {
				err := h.update(t, cr)
				switch {
				case err == nil:
					writers = append(writers, cr.Name)
				case !errors.Is(err, passwordpolicy.ErrSingleton):
					t.Fatalf("Update %s: %v", cr.Name, err)
				}
			}
			if len(writers) != 1 || writers[0] != p[0].name {
				t.Errorf("writers = %v, want only %s", writers, p[0].name)
			}
		})
	}
}

func backendOf(t *testing.T, url string) string {
	t.Helper()
	b, err := rauthyconn.BackendIdentity(url + "/auth/v1")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func mustCreate(t *testing.T, kc kube.Client, o kube.Object) {
	t.Helper()
	if err := kc.Create(t.Context(), o); err != nil {
		t.Fatalf("create %T %s: %v", o, o.GetName(), err)
	}
}
