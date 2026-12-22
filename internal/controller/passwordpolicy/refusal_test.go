package passwordpolicy_test

import (
	"errors"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kube "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
)

// refusal is B, refused by the guard because of X, and B's status right
// after its write.
type refusal struct {
	x, b    *v1alpha1.PasswordPolicy
	written v1alpha1.PasswordPolicyStatus
}

// supersededAndRefused sets up B, which wrote instance A, and the older X,
// whose later record of A supersedes B's, and has the guard refuse B's
// rewrite because of X; B's status is saved as the reconciler saves it.
func supersededAndRefused(t *testing.T, h *harness) refusal {
	t.Helper()
	b := newPolicy("b", 0)
	mustCreate(t, h.kube, b.DeepCopy())
	h.mustUpdate(t, b)
	save(t, h, b)
	written := *b.Status.DeepCopy()

	h.clock.Step(time.Minute)
	x := newPolicy("x", time.Hour)
	mustCreate(t, h.kube, x.DeepCopy())
	x.Status.Backend = b.Status.Backend
	x.Status.AtProvider.AppliedAt = new(metav1.NewTime(h.clock.Now()))
	save(t, h, x)

	if h.observe(t, b).ResourceUpToDate {
		t.Fatal("B reports up to date, but X recorded a later write to A")
	}
	if err := h.update(t, b); !errors.Is(err, passwordpolicy.ErrSingleton) {
		t.Fatalf("B's Update = %v, want refused for X", err)
	}
	save(t, h, b)
	return refusal{x: x, b: b, written: written}
}

// TestRefusedWriteIsWrittenOnceTheRefusalLifts: B, superseded by the older
// X's later write and refused by the guard because of X, does not report up
// to date once X is gone or moved to another instance, though nothing in its
// spec, its config or its age changed: Rauthy still holds X's policy, so B
// writes again.
func TestRefusedWriteIsWrittenOnceTheRefusalLifts(t *testing.T) {
	t.Parallel()
	for name, lift := range map[string]func(*testing.T, *harness, *v1alpha1.PasswordPolicy){
		"X deleted": func(t *testing.T, h *harness, x *v1alpha1.PasswordPolicy) {
			t.Helper()
			if err := h.kube.Delete(t.Context(), x); err != nil {
				t.Fatal(err)
			}
		},
		"X moved to another instance": func(t *testing.T, h *harness, x *v1alpha1.PasswordPolicy) {
			t.Helper()
			x.Status.Backend = backendOf(t, h.f.srv.URL+"/b")
			save(t, h, x)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			r := supersededAndRefused(t, h)
			x, b := r.x, r.b
			lift(t, h, x)
			if h.observe(t, b).ResourceUpToDate {
				t.Error("B reports up to date, but Rauthy holds X's policy")
			}
			wantReady(t, b, "B after the refusal lifted", corev1.ConditionFalse)
			h.mustUpdate(t, b)
			if !h.observe(t, b).ResourceUpToDate {
				t.Error("B does not report up to date after it wrote again")
			}
		})
	}
}

// TestRefusedWriteKeepsItsPlace: the refused B keeps the instance and the
// time of its write, so a younger C that recorded A earlier is still
// superseded by B and still refused because of it.
func TestRefusedWriteKeepsItsPlace(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	r := supersededAndRefused(t, h)
	x, b, written := r.x, r.b, r.written
	if b.Status.Backend != written.Backend || !b.Status.AtProvider.AppliedAt.Equal(written.AtProvider.AppliedAt) {
		t.Fatalf("after the refusal B records %q at %v, want %q at %v as after its write",
			b.Status.Backend, b.Status.AtProvider.AppliedAt, written.Backend, written.AtProvider.AppliedAt)
	}
	if err := h.kube.Delete(t.Context(), x); err != nil {
		t.Fatal(err)
	}

	c := newPolicy("c", -time.Hour)
	mustCreate(t, h.kube, c.DeepCopy())
	if err := h.kube.Get(t.Context(), kube.ObjectKeyFromObject(c), c); err != nil {
		t.Fatal(err)
	}
	c.Status = *written.DeepCopy()
	c.Status.AtProvider.AppliedAt = new(metav1.NewTime(written.AtProvider.AppliedAt.Add(-time.Second)))
	c.Status.AtProvider.AppliedGeneration = c.GetGeneration()
	save(t, h, c)
	if h.observe(t, c).ResourceUpToDate {
		t.Error("C reports up to date, but B recorded a later write to A")
	}
	if err := h.update(t, c); !errors.Is(err, passwordpolicy.ErrSingleton) {
		t.Errorf("C's Update = %v, want refused for B", err)
	}
}
