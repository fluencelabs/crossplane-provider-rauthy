package passwordpolicy_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
)

// TestFailedFirstWriteClaims: X, with no record, writes instance A and the
// write fails. If Rauthy may have stored it, X records A and Y, though older,
// is refused: the first writer keeps the instance. If Rauthy refused it with
// a 4xx, X records nothing and Y may write.
func TestFailedFirstWriteClaims(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		fail    func(f *fakeRauthy)
		claimed bool
		// class is the failure class the error shows; empty for an answer.
		class string
	}{
		"500":                {fail: func(f *fakeRauthy) { f.failPut = http.StatusInternalServerError }, claimed: true},
		"timeout after send": {fail: func(f *fakeRauthy) { f.hangPut = true }, claimed: true, class: "Timeout"},
		"401":                {fail: func(f *fakeRauthy) { f.failPut = http.StatusUnauthorized }},
		"429":                {fail: func(f *fakeRauthy) { f.failPut = http.StatusTooManyRequests }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			checkFailedFirstWrite(t, tc.fail, tc.claimed, tc.class)
		})
	}
}

func checkFailedFirstWrite(t *testing.T, fail func(f *fakeRauthy), claimed bool, class string) {
	t.Helper()
	h := newHarness(t)
	x := newPolicy("x", 0)
	mustCreate(t, h.kube, x.DeepCopy())
	h.f.mu.Lock()
	fail(h.f)
	h.f.mu.Unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	_, err := h.connect(t, x).Update(ctx, x)
	if err == nil {
		t.Fatal("Update succeeded, want the failed write reported")
	}
	if class != "" {
		wantFailureClass(t, err, class)
	}
	// The reconciler persists status after a failed Update too.
	save(t, h, x)
	h.f.mu.Lock()
	h.f.failPut, h.f.hangPut = 0, false
	h.f.mu.Unlock()

	y := newPolicy("y", time.Hour)
	mustCreate(t, h.kube, y.DeepCopy())
	err = h.update(t, y)
	if claimed {
		wantErr(t, err, passwordpolicy.ErrSingleton)
		return
	}
	if err != nil {
		t.Fatalf("Y refused after X's write was refused by Rauthy: %v", err)
	}
}
