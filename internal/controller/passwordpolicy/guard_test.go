package passwordpolicy_test

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/crossplane/crossplane-runtime/v2/pkg/meta"
	xpv2 "github.com/crossplane/crossplane/apis/v2/core/v2"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kube "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/rauthyconn"
)

// guardCase is another PasswordPolicy beside the one being written, "mine"
// in policyNamespace created at epoch, and the error that refuses mine, if
// any, with what that error must say and the text of the failure behind it,
// which it must not repeat.
type guardCase struct {
	other   *v1alpha1.PasswordPolicy
	setup   func(h *harness, other *v1alpha1.PasswordPolicy)
	mine    func(h *harness, cr *v1alpha1.PasswordPolicy)
	deleted bool
	refused error
	says    string
	cause   string
}

// TestSingletonGuard: a PasswordPolicy does not write while another one
// manages the same Rauthy instance: the first to write keeps it, and of two
// that both wrote the older one does. One that records the instance blocks
// even while it cannot write: paused, with no management policies, or with no
// API key to send.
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
	unreadable := func(cause error) func(*harness, *v1alpha1.PasswordPolicy) {
		return func(h *harness, other *v1alpha1.PasswordPolicy) {
			movedTo("broken", "/auth/v1")(h, other)
			h.intercept(interceptor.Funcs{Get: func(
				ctx context.Context, c kube.WithWatch, key kube.ObjectKey, obj kube.Object, opts ...kube.GetOption,
			) error {
				if key.Name == "broken" {
					return cause
				}
				return c.Get(ctx, key, obj, opts...)
			}})
		}
	}
	cases := map[string]guardCase{
		"newer, records this backend": {
			other:   newPolicy("rival", -hour),
			setup:   recorded,
			refused: passwordpolicy.ErrSingleton,
		},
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
			other: newPolicy("rival", hour), setup: recorded, mine: recorded, refused: passwordpolicy.ErrSingleton,
		},
		"newer, both record this backend": {other: newPolicy("rival", -hour), setup: recorded, mine: recorded},
		"same age, earlier name, both record this backend": {
			other: newPolicy("a-rival", 0), setup: recorded, mine: recorded, refused: passwordpolicy.ErrSingleton,
		},
		"same age, later name, both record this backend": {
			other: newPolicy("z-rival", 0), setup: recorded, mine: recorded,
		},
		"older, records this backend, moved to another instance": {
			other: newPolicy("rival", hour), setup: movedTo("elsewhere", "/elsewhere"),
		},
		"older, records this backend, moved to a twin config of this instance": {
			other: newPolicy("rival", hour), setup: movedTo("twin", "/auth/v1/"), refused: passwordpolicy.ErrSingleton,
		},
		"older, records this backend, its config deleted": {
			other: newPolicy("rival", hour), setup: movedTo("missing", ""),
		},
		"older, records this backend, its config unreadable": {
			other:   newPolicy("rival", hour),
			setup:   unreadable(kerrors.NewServiceUnavailable("etcd is down")),
			refused: passwordpolicy.ErrSingletonUnknown,
			says:    "reason " + string(metav1.StatusReasonServiceUnavailable),
			cause:   "etcd is down",
		},
		"older, records this backend, its config read fails without an API status": {
			other:   newPolicy("rival", hour),
			setup:   unreadable(errors.New("dial tcp 10.0.0.1:6443: connect: connection refused")),
			refused: passwordpolicy.ErrSingletonUnknown,
			says:    "reason Unknown",
			cause:   "connection refused",
		},
		"older, records this backend, its config read times out": {
			other:   newPolicy("rival", hour),
			setup:   unreadable(context.DeadlineExceeded),
			refused: passwordpolicy.ErrSingletonUnknown,
			says:    "reason Timeout",
			cause:   context.DeadlineExceeded.Error(),
		},
		"older, records this backend, its config read hits an API server timeout": {
			other:   newPolicy("rival", hour),
			setup:   unreadable(kerrors.NewTimeoutError("slow etcd", 1)),
			refused: passwordpolicy.ErrSingletonUnknown,
			says:    "reason Timeout",
			cause:   "slow etcd",
		},
		"older, records this backend, its config read is canceled": {
			other:   newPolicy("rival", hour),
			setup:   unreadable(context.Canceled),
			refused: passwordpolicy.ErrSingletonUnknown,
			says:    "reason Canceled",
			cause:   context.Canceled.Error(),
		},
		"older, records this backend, its config read fails with an API status without a reason": {
			other: newPolicy("rival", hour),
			setup: unreadable(&kerrors.StatusError{ErrStatus: metav1.Status{
				Status: metav1.StatusFailure, Code: http.StatusInternalServerError, Message: "no reason given",
			}}),
			refused: passwordpolicy.ErrSingletonUnknown,
			says:    "reason Unknown",
			cause:   "no reason given",
		},
		"older, records this backend, its config URL unusable": {
			other: newPolicy("rival", hour),
			setup: func(h *harness, other *v1alpha1.PasswordPolicy) {
				recorded(h, other)
				mustCreate(t, h.kube, providerConfig("ftp", "ftp://"+strings.TrimPrefix(h.f.srv.URL, "http://")))
				other.Spec.ProviderConfigReference.Name = "ftp"
			},
		},
		"older, records this backend, refers to a namespaced config": {
			other: newPolicy("rival", hour),
			setup: func(h *harness, other *v1alpha1.PasswordPolicy) {
				recorded(h, other)
				other.Spec.ProviderConfigReference.Kind = "ProviderConfig"
			},
		},
		"older, records this backend, no providerConfigRef": {
			other: newPolicy("rival", hour),
			setup: func(h *harness, other *v1alpha1.PasswordPolicy) {
				recorded(h, other)
				other.Spec.ProviderConfigReference = nil
			},
		},
		"older, records this backend, paused": {
			other: newPolicy("rival", hour, func(cr *v1alpha1.PasswordPolicy) {
				cr.SetAnnotations(map[string]string{meta.AnnotationKeyReconciliationPaused: "true"})
			}),
			setup:   recorded,
			refused: passwordpolicy.ErrSingleton,
		},
		"older, records this backend, managementPolicies []": {
			other: newPolicy("rival", hour, func(cr *v1alpha1.PasswordPolicy) {
				cr.Spec.ManagementPolicies = xpv2.ManagementPolicies{}
			}),
			setup:   recorded,
			refused: passwordpolicy.ErrSingleton,
		},
		"older, records this backend, its config names a missing API key secret": {
			other: newPolicy("rival", hour),
			setup: func(h *harness, other *v1alpha1.PasswordPolicy) {
				recorded(h, other)
				pc := providerConfig("keyless", h.f.srv.URL)
				pc.Spec.Credentials.SecretRef.Name = "missing"
				mustCreate(t, h.kube, pc)
				other.Spec.ProviderConfigReference.Name = "keyless"
			},
			refused: passwordpolicy.ErrSingleton,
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
	before := *cr.Status.DeepCopy()
	err := h.update(t, cr)
	puts := h.f.count(http.MethodPut)
	if tc.refused == nil {
		if err != nil || puts != 1 {
			t.Fatalf("Update = %v with %d PUTs, want one write", err, puts)
		}
		return
	}
	wantErr(t, err, tc.refused)
	// A write the guard refuses is not made, so status stays as it was: no
	// case here moves cr to another instance, whose record would be dropped.
	if cr.Status.Backend != before.Backend || !reflect.DeepEqual(cr.Status.AtProvider, before.AtProvider) {
		t.Errorf("status = backend %q, atProvider %+v, want %q, %+v as before the refusal",
			cr.Status.Backend, cr.Status.AtProvider, before.Backend, before.AtProvider)
	}
	// Not knowing is not the same as knowing another resource manages it.
	if !errors.Is(tc.refused, passwordpolicy.ErrSingleton) && errors.Is(err, passwordpolicy.ErrSingleton) {
		t.Errorf("error %q claims another PasswordPolicy manages the instance", err)
	}
	if !strings.Contains(err.Error(), tc.says) {
		t.Errorf("error %q does not say %q", err, tc.says)
	}
	if puts != 0 {
		t.Errorf("%d PUTs, want none", puts)
	}
	// Whoever may see mine must not learn of a resource they may not read;
	// only the provider's log names it.
	if strings.Contains(err.Error(), tc.other.Name) {
		t.Errorf("error %q names the other PasswordPolicy", err)
	}
	if ref := tc.other.GetProviderConfigReference(); ref != nil && strings.Contains(err.Error(), ref.Name) {
		t.Errorf("error %q names the other PasswordPolicy's config %q", err, ref.Name)
	}
	if tc.cause != "" && strings.Contains(err.Error(), tc.cause) {
		t.Errorf("error %q repeats the failure %q behind it", err, tc.cause)
	}
	checkRefusalLog(t, h, tc, cr)
}

// checkRefusalLog checks that the provider's log names mine, the other
// PasswordPolicy that blocks it and the failure behind the refusal.
func checkRefusalLog(t *testing.T, h *harness, tc guardCase, cr *v1alpha1.PasswordPolicy) {
	t.Helper()
	key := kube.ObjectKeyFromObject(tc.other).String()
	if !h.log.logged("recorded-by", key) || !h.log.logged("refused", kube.ObjectKeyFromObject(cr).String()) {
		t.Errorf("the provider log %v does not name %s as the blocker of mine", h.log.entries, key)
	}
	if tc.cause != "" && !h.log.loggedContaining("error", tc.cause) {
		t.Errorf("the provider log %v does not name the failure %q under error", h.log.entries, tc.cause)
	}
}

// TestSingletonGuardSkipsItself: the stored copy of the resource being
// written records this Rauthy instance while the copy in hand does not yet,
// as after a status update the reconcile has not seen. The guard does not
// take the stored copy for another resource.
func TestSingletonGuardSkipsItself(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	stored := newPolicy("mine", 0, func(cr *v1alpha1.PasswordPolicy) {
		cr.Status.Backend = backendOf(t, h.f.srv.URL)
	})
	mustCreate(t, h.kube, stored)
	cr := stored.DeepCopy()
	cr.Status.Backend = ""
	err := h.update(t, cr)
	if err != nil {
		t.Fatalf("Update = %v, want the write", err)
	}
	if n := h.f.count(http.MethodPut); n != 1 {
		t.Errorf("%d PUTs, want 1", n)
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

// TestSingletonGuardWithoutNamespace: a guard that knows no allowed
// namespace refuses to write rather than look in every namespace.
func TestSingletonGuardWithoutNamespace(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	lists := 0
	r := interceptor.NewClient(h.kube, interceptor.Funcs{List: func(
		ctx context.Context, c kube.WithWatch, l kube.ObjectList, opts ...kube.ListOption,
	) error {
		lists++
		return c.List(ctx, l, opts...)
	}})
	if err := passwordpolicy.CheckSingleton(t.Context(), r, "", newPolicy("mine", 0)); err == nil {
		t.Error("CheckSingleton without a namespace = nil, want an error")
	}
	if lists != 0 {
		t.Errorf("%d lists, want none", lists)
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
	return rauthyconn.BackendIdentity(url + "/auth/v1")
}

func mustCreate(t *testing.T, kc kube.Client, o kube.Object) {
	t.Helper()
	if err := kc.Create(t.Context(), o); err != nil {
		t.Fatalf("create %T %s: %v", o, o.GetName(), err)
	}
}
