package passwordpolicy_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kube "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
)

// TestConnectNamespace: only a PasswordPolicy in the namespace the provider
// allows is connected; any other is refused before its usage is tracked or
// anything is sent, and with no namespace allowed every one is.
func TestConnectNamespace(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		allowed, ns string
		writes      bool
	}{
		"the allowed namespace":  {allowed: policyNamespace, ns: policyNamespace, writes: true},
		"another namespace":      {allowed: policyNamespace, ns: "tenant"},
		"no namespace allowed":   {allowed: "", ns: policyNamespace},
		"a prefix of it allowed": {allowed: "rau", ns: policyNamespace},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.conn.Namespace = tc.allowed
			cr := newPolicy("default", 0, func(cr *v1alpha1.PasswordPolicy) { cr.Namespace = tc.ns })
			if tc.writes {
				wantWritten(t, h, cr)
				return
			}
			wantRefused(t, h, cr)
		})
	}
}

// wantWritten checks that cr connects and an Update writes the policy.
func wantWritten(t *testing.T, h *harness, cr *v1alpha1.PasswordPolicy) {
	t.Helper()
	e, err := h.conn.Connect(context.Background(), cr)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, uerr := e.Update(context.Background(), cr); uerr != nil {
		t.Fatalf("Update: %v", uerr)
	}
	if n := h.f.count(http.MethodPut); n != 1 {
		t.Errorf("%d PUTs, want 1", n)
	}
}

// wantRefused checks that connecting cr is refused, naming its namespace,
// before its usage is tracked or anything is sent.
func wantRefused(t *testing.T, h *harness, cr *v1alpha1.PasswordPolicy) {
	t.Helper()
	_, err := h.conn.Connect(context.Background(), cr)
	wantErr(t, err, passwordpolicy.ErrNamespace)
	for _, s := range []string{`"` + cr.Namespace + `"`, "--password-policy-namespace"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error %q does not name %s", err, s)
		}
	}
	if n := h.usage.n.Load(); n != 0 {
		t.Errorf("usage tracked %d times, want none", n)
	}
	if n := h.f.count(http.MethodPut); n != 0 {
		t.Errorf("%d PUTs, want none", n)
	}
}

// TestDeleteOutsideTheNamespace: a PasswordPolicy outside the allowed
// namespace that is being deleted still connects, so its finalizer, added
// while its namespace was allowed, is removed.
func TestDeleteOutsideTheNamespace(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	cr := newPolicy("default", 0, func(cr *v1alpha1.PasswordPolicy) {
		cr.Namespace = "tenant"
		now := metav1.NewTime(epoch)
		cr.DeletionTimestamp = &now
	})
	o, err := h.connect(t, cr).Observe(context.Background(), cr)
	if err != nil || o.ResourceExists {
		t.Fatalf("Observe = %+v, %v; want gone", o, err)
	}
	if n := h.usage.n.Load(); n != 0 {
		t.Errorf("usage tracked %d times, want none", n)
	}
}

// failingUsage refuses to track.
type failingUsage struct{}

func (failingUsage) Track(context.Context, resource.ModernManaged) error {
	return errors.New("cannot create the usage")
}

// TestConnectTrackFails: when the usage cannot be recorded, Connect fails
// before it reads the config, so no write goes out through a config whose
// deletion the usage would have held back.
func TestConnectTrackFails(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	var gets atomic.Int32
	h.intercept(interceptor.Funcs{Get: func(
		ctx context.Context, c kube.WithWatch, key kube.ObjectKey, obj kube.Object, opts ...kube.GetOption,
	) error {
		gets.Add(1)
		return c.Get(ctx, key, obj, opts...)
	}})
	h.conn.Usage = failingUsage{}
	if _, err := h.conn.Connect(context.Background(), newPolicy("default", 0)); err == nil ||
		!strings.Contains(err.Error(), "cannot track") {
		t.Fatalf("Connect error = %v, want the usage failure", err)
	}
	if n := gets.Load(); n != 0 {
		t.Errorf("%d reads before the usage was tracked, want none", n)
	}
}

// TestReadsUncached: the config, its key and the PasswordPolicies the guard
// compares are read through Reader, never the cached Kube client, which may
// miss a PasswordPolicy that has just written.
func TestReadsUncached(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	stale := errors.New("read through the cache")
	h.conn.Reader = h.kube
	h.conn.Kube = interceptor.NewClient(h.kube, interceptor.Funcs{
		Get: func(context.Context, kube.WithWatch, kube.ObjectKey, kube.Object, ...kube.GetOption) error {
			return stale
		},
		List: func(context.Context, kube.WithWatch, kube.ObjectList, ...kube.ListOption) error { return stale },
	})
	other := newPolicy("rival", 0, func(cr *v1alpha1.PasswordPolicy) {
		cr.Status.Backend = backendOf(t, h.f.srv.URL)
	})
	mustCreate(t, h.kube, other)
	err := h.update(t, newPolicy("mine", 0))
	wantErr(t, err, passwordpolicy.ErrSingleton)
}

// TestDefaultResync: a Connector without Resync trusts a write for
// DefaultResync.
func TestDefaultResync(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.conn.Resync = 0
	cr := newPolicy("default", 0)
	h.mustUpdate(t, cr)
	h.clock.Step(passwordpolicy.DefaultResync - 1)
	if o := h.observe(t, cr); !o.ResourceUpToDate {
		t.Error("not up to date just before DefaultResync")
	}
	h.clock.Step(1)
	if o := h.observe(t, cr); o.ResourceUpToDate {
		t.Error("still up to date at DefaultResync")
	}
}
