package passwordpolicy_test

import (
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
	if !strings.Contains(err.Error(), `"`+other.Name+`"`) {
		t.Errorf("error %q does not name the other PasswordPolicy", err)
	}
	if puts != 0 {
		t.Errorf("%d PUTs, want none", puts)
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
