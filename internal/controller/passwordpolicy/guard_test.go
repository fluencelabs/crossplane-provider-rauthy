package passwordpolicy_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	kube "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/rauthyconn"
)

// TestSingletonGuard: a PasswordPolicy does not write while another one
// claims the same Rauthy instance.
func TestSingletonGuard(t *testing.T) {
	t.Parallel()
	const hour = time.Hour
	recorded := func(backend func(h *harness) string) func(*harness, *v1alpha1.PasswordPolicy) {
		return func(h *harness, cr *v1alpha1.PasswordPolicy) { cr.Status.Backend = backend(h) }
	}
	this := func(h *harness) string { return backendOf(t, h.f.srv.URL) }
	usesConfig := func(name string) func(*harness, *v1alpha1.PasswordPolicy) {
		return func(_ *harness, cr *v1alpha1.PasswordPolicy) { cr.Spec.ProviderConfigReference.Name = name }
	}
	// mine is named "mine" in policyNamespace, created at age 0.
	in := func(ns string) func(*v1alpha1.PasswordPolicy) {
		return func(cr *v1alpha1.PasswordPolicy) { cr.Namespace = ns }
	}
	cases := map[string]struct {
		other   *v1alpha1.PasswordPolicy
		setup   func(h *harness, other *v1alpha1.PasswordPolicy)
		mine    func(h *harness, cr *v1alpha1.PasswordPolicy)
		deleted bool
		refused bool
	}{
		"newer, records this backend": {
			other: newPolicy("other", -hour), setup: recorded(this), refused: true,
		},
		"older, records another backend": {
			other:   newPolicy("other", hour),
			setup:   recorded(func(*harness) string { return "sha256:elsewhere" }),
			refused: false,
		},
		"older, same config, nothing recorded": {other: newPolicy("other", hour), refused: true},
		"newer, same config, nothing recorded": {other: newPolicy("other", -hour), refused: false},
		"same age, earlier name, same config":  {other: newPolicy("a-policy", 0), refused: true},
		"same age, later name, same config":    {other: newPolicy("z-policy", 0), refused: false},
		"older, config missing, nothing recorded": {
			other: newPolicy("other", hour), setup: usesConfig("missing"), refused: false,
		},
		"older, another config for the same URL": {
			other: newPolicy("other", hour),
			setup: func(h *harness, other *v1alpha1.PasswordPolicy) {
				mustCreate(t, h.kube, providerConfig("twin", h.f.srv.URL+"/auth/v1/"))
				usesConfig("twin")(h, other)
			},
			refused: true,
		},
		"older, another config for another URL": {
			other: newPolicy("other", hour),
			setup: func(h *harness, other *v1alpha1.PasswordPolicy) {
				mustCreate(t, h.kube, providerConfig("elsewhere", h.f.srv.URL+"/elsewhere"))
				usesConfig("elsewhere")(h, other)
			},
			refused: false,
		},
		"older, being deleted, records this backend": {
			other: newPolicy("other", hour),
			setup: func(h *harness, other *v1alpha1.PasswordPolicy) {
				recorded(this)(h, other)
				other.Finalizers = []string{"finalizer.managedresource.crossplane.io"}
			},
			deleted: true,
			refused: false,
		},
		"older, nothing recorded, while this one records the backend": {
			other:   newPolicy("other", hour),
			mine:    recorded(this),
			refused: false,
		},
		"older, both record this backend": {
			other: newPolicy("other", hour), setup: recorded(this), mine: recorded(this), refused: true,
		},
		"newer, both record this backend": {
			other: newPolicy("other", -hour), setup: recorded(this), mine: recorded(this), refused: false,
		},
		"same age, earlier name, both record this backend": {
			other: newPolicy("a-policy", 0), setup: recorded(this), mine: recorded(this), refused: true,
		},
		"same age, later name, both record this backend": {
			other: newPolicy("z-policy", 0), setup: recorded(this), mine: recorded(this), refused: false,
		},
		"same age and name, earlier namespace, both record this backend": {
			other: newPolicy("mine", 0, in("a-namespace")), setup: recorded(this), mine: recorded(this), refused: true,
		},
		"same age and name, later namespace, both record this backend": {
			other: newPolicy("mine", 0, in("z-namespace")), setup: recorded(this), mine: recorded(this), refused: false,
		},
		"same age, later name, earlier namespace, both record this backend": {
			other: newPolicy("z-policy", 0, in("a-namespace")),
			setup: recorded(this), mine: recorded(this), refused: true,
		},
		"older, another namespace, records this backend": {
			other: newPolicy("other", hour, in("elsewhere")), setup: recorded(this), refused: true,
		},
		"same age and name, earlier namespace, same config": {
			other: newPolicy("mine", 0, in("a-namespace")), refused: true,
		},
		"same age and name, later namespace, same config": {
			other: newPolicy("mine", 0, in("z-namespace")), refused: false,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			checkGuard(t, tc.other, tc.setup, tc.mine, tc.deleted, tc.refused)
		})
	}
}

func checkGuard(
	t *testing.T,
	other *v1alpha1.PasswordPolicy,
	setup, mine func(*harness, *v1alpha1.PasswordPolicy),
	deleted, refused bool,
) {
	t.Helper()
	h := newHarness(t)
	if setup != nil {
		setup(h, other)
	}
	mustCreate(t, h.kube, other)
	if deleted {
		// The finalizer keeps it, with a deletion timestamp.
		if err := h.kube.Delete(t.Context(), other); err != nil {
			t.Fatal(err)
		}
	}
	cr := newPolicy("mine", 0)
	if mine != nil {
		mine(h, cr)
	}
	err := h.update(t, cr)
	puts := h.f.count(http.MethodPut)
	if !refused {
		if err != nil || puts != 1 {
			t.Fatalf("Update = %v with %d PUTs, want one write", err, puts)
		}
		return
	}
	wantErr(t, err, passwordpolicy.ErrSingleton)
	if !strings.Contains(err.Error(), `"`+other.Namespace+"/"+other.Name+`"`) {
		t.Errorf("error %q does not name the other PasswordPolicy", err)
	}
	if puts != 0 {
		t.Errorf("%d PUTs, want none", puts)
	}
}

// TestSingletonGuardOneWriter: of two PasswordPolicies that both record the
// same Rauthy instance, exactly one keeps writing, whichever is reconciled,
// for every way their age, namespace and name can order them.
func TestSingletonGuardOneWriter(t *testing.T) {
	t.Parallel()
	type id struct {
		ns, name string
		age      time.Duration
	}
	pairs := map[string][2]id{
		"different age":                    {{"rauthy", "a", time.Hour}, {"rauthy", "b", 0}},
		"same age":                         {{"rauthy", "a", 0}, {"rauthy", "b", 0}},
		"same age and name":                {{"one", "policy", 0}, {"two", "policy", 0}},
		"same age, name against namespace": {{"one", "z", 0}, {"two", "a", 0}},
	}
	for name, p := range pairs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			backend := backendOf(t, h.f.srv.URL)
			var objs [2]*v1alpha1.PasswordPolicy
			for i, o := range p {
				objs[i] = newPolicy(o.name, o.age, func(cr *v1alpha1.PasswordPolicy) {
					cr.Namespace = o.ns
					cr.Status.Backend = backend
				})
				mustCreate(t, h.kube, objs[i].DeepCopy())
			}
			var writers []string
			for _, cr := range objs {
				err := h.update(t, cr)
				switch {
				case err == nil:
					writers = append(writers, cr.Namespace+"/"+cr.Name)
				case !errors.Is(err, passwordpolicy.ErrSingleton):
					t.Fatalf("Update %s/%s: %v", cr.Namespace, cr.Name, err)
				}
			}
			if want := p[0].ns + "/" + p[0].name; len(writers) != 1 || writers[0] != want {
				t.Errorf("writers = %v, want only %s", writers, want)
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
