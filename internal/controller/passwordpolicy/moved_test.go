package passwordpolicy_test

import (
	"net/http"
	"testing"
	"time"

	kube "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
)

// TestMovedAwayAndBack: X writes instance A, its config moves to B and the
// write to B fails, Y takes A, and X's config returns to A within resync.
// X's record of A lapsed when it moved, so X neither reports up to date nor
// takes A back from Y, although X is the older one.
func TestMovedAwayAndBack(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	mustCreate(t, h.kube, providerConfig("b", h.f.srv.URL+"/b"))
	x := newPolicy("x", time.Hour)
	mustCreate(t, h.kube, x.DeepCopy())
	h.mustUpdate(t, x)
	save(t, h, x)

	x.Spec.ProviderConfigReference.Name = "b"
	h.f.failPut = http.StatusServiceUnavailable
	if err := h.update(t, x); err == nil {
		t.Fatal("Update to B succeeded, want the failed write reported")
	}
	// The reconciler persists status after a failed Update too.
	save(t, h, x)
	h.f.failPut = 0

	h.clock.Step(time.Minute)
	y := newPolicy("y", 0)
	mustCreate(t, h.kube, y.DeepCopy())
	h.mustUpdate(t, y)
	save(t, h, y)

	x.Spec.ProviderConfigReference.Name = "default"
	save(t, h, x)
	if h.observe(t, x).ResourceUpToDate {
		t.Error("X reports up to date on a record of A that lapsed when it moved to B")
	}
	puts := h.f.count(http.MethodPut)
	wantErr(t, h.update(t, x), passwordpolicy.ErrSingleton)
	if n := h.f.count(http.MethodPut) - puts; n != 0 {
		t.Errorf("X made %d PUTs to A, which Y manages, want none", n)
	}
}

// TestLaterWriteSupersedes: X writes instance A, its config moves to B and
// back before X is reconciled again, and in between Y writes A. Both then
// hold a fresh record of A, but only Y's write is the policy A holds, so X
// does not report up to date.
func TestLaterWriteSupersedes(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	mustCreate(t, h.kube, providerConfig("b", h.f.srv.URL+"/b"))
	x := newPolicy("x", time.Hour)
	mustCreate(t, h.kube, x.DeepCopy())
	h.mustUpdate(t, x)
	x.Spec.ProviderConfigReference.Name = "b"
	save(t, h, x)

	h.clock.Step(time.Minute)
	y := newPolicy("y", 0, func(cr *v1alpha1.PasswordPolicy) {
		cr.Spec.ForProvider.ValidDays = new(int32(30))
	})
	mustCreate(t, h.kube, y.DeepCopy())
	h.mustUpdate(t, y)
	save(t, h, y)

	x.Spec.ProviderConfigReference.Name = "default"
	save(t, h, x)
	if h.observe(t, x).ResourceUpToDate {
		t.Error("X reports up to date, but Y wrote A after it")
	}
	if !h.observe(t, y).ResourceUpToDate {
		t.Error("Y, which wrote A last, does not report up to date")
	}
}

// save stores cr's spec and status in the fake API server, as the reconciler
// and the user would.
func save(t *testing.T, h *harness, cr *v1alpha1.PasswordPolicy) {
	t.Helper()
	stored := &v1alpha1.PasswordPolicy{}
	if err := h.kube.Get(t.Context(), kube.ObjectKeyFromObject(cr), stored); err != nil {
		t.Fatal(err)
	}
	stored.Spec = *cr.Spec.DeepCopy()
	stored.Status = *cr.Status.DeepCopy()
	if err := h.kube.Update(t.Context(), stored); err != nil {
		t.Fatal(err)
	}
}
