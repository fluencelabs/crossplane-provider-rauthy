package passwordpolicy_test

import (
	"context"
	"net/http"
	"reflect"
	"testing"
	"time"

	xpv2 "github.com/crossplane/crossplane/apis/v2/core/v2"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kube "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/rauthyconn"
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

// TestRefusedMoveDropsTheRecord: X writes instance A, its config moves to B
// and the write to B is refused, by Rauthy or by the guard. The refused write
// is not recorded, and X's record of A is dropped all the same, so when Y
// takes A and X's config returns to A, X does not take A back from Y,
// although X is the older one.
func TestRefusedMoveDropsTheRecord(t *testing.T) {
	t.Parallel()
	// Each refuse arranges the refusal and returns the check of the error.
	for name, refuse := range map[string]func(t *testing.T, h *harness) func(error){
		"Rauthy refuses the write": func(t *testing.T, h *harness) func(error) {
			t.Helper()
			h.f.failPut = http.StatusUnauthorized
			puts := h.f.countCall(http.MethodPut + " /b" + policyPath)
			return func(err error) {
				if !rauthyconn.IsClientError(err) {
					t.Errorf("Update to B failed with %v, want Rauthy's 4xx", err)
				}
				if h.f.countCall(http.MethodPut+" /b"+policyPath) == puts {
					t.Error("no PUT reached B, want Rauthy to refuse one")
				}
			}
		},
		"the guard refuses the write": func(t *testing.T, h *harness) func(error) {
			t.Helper()
			mustCreate(t, h.kube, newPolicy("z", 0, func(cr *v1alpha1.PasswordPolicy) {
				cr.Spec.ProviderConfigReference.Name = "b"
				cr.Status.Backend = backendOf(t, h.f.srv.URL+"/b")
			}))
			return func(err error) { wantErr(t, err, passwordpolicy.ErrSingleton) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			mustCreate(t, h.kube, providerConfig("b", h.f.srv.URL+"/b"))
			x := newPolicy("x", time.Hour)
			mustCreate(t, h.kube, x.DeepCopy())
			h.mustUpdate(t, x)
			save(t, h, x)

			x.Spec.ProviderConfigReference.Name = "b"
			save(t, h, x)
			check := refuse(t, h)
			err := h.update(t, x)
			if err == nil {
				t.Fatal("Update to B succeeded, want it refused")
			}
			check(err)
			if x.Status.Backend != "" || !reflect.DeepEqual(x.Status.AtProvider, v1alpha1.PasswordPolicyObservation{}) {
				t.Errorf(
					"status after the refused write to B = backend %q, atProvider %+v, want the record of A dropped",
					x.Status.Backend,
					x.Status.AtProvider,
				)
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
			puts := h.f.count(http.MethodPut)
			wantErr(t, h.update(t, x), passwordpolicy.ErrSingleton)
			if n := h.f.count(http.MethodPut) - puts; n != 0 {
				t.Errorf("X made %d PUTs to A, which Y manages, want none", n)
			}
		})
	}
}

// TestLaterWriteSupersedes: X writes instance A, the url of its
// ClusterProviderConfig moves to B and back before X is reconciled again, and
// in between Y writes A through a config of its own. The edit bumps no
// generation of X, so X's record of A still matches in hash, age and
// generation; only Y's later record of A tells that A holds Y's policy, so X
// reports neither up to date nor Ready, while Y stays Ready.
func TestLaterWriteSupersedes(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	mustCreate(t, h.kube, providerConfig("a", h.f.srv.URL))
	x := newPolicy("x", time.Hour)
	mustCreate(t, h.kube, x.DeepCopy())
	h.mustUpdate(t, x)
	save(t, h, x)
	setURL(t, h, "default", h.f.srv.URL+"/b")

	h.clock.Step(time.Minute)
	y := newPolicy("y", 0, func(cr *v1alpha1.PasswordPolicy) {
		cr.Spec.ProviderConfigReference.Name = "a"
		cr.Spec.ForProvider.ValidDays = new(int32(30))
	})
	mustCreate(t, h.kube, y.DeepCopy())
	h.mustUpdate(t, y)
	save(t, h, y)

	setURL(t, h, "default", h.f.srv.URL)
	if err := h.kube.Get(t.Context(), kube.ObjectKeyFromObject(x), x); err != nil {
		t.Fatal(err)
	}
	if x.Status.AtProvider.AppliedGeneration != x.GetGeneration() {
		t.Fatalf("X's generation moved from %d to %d, want only the config edited",
			x.Status.AtProvider.AppliedGeneration, x.GetGeneration())
	}
	wantReady(t, x, "X before Observe", corev1.ConditionTrue)
	if h.observe(t, x).ResourceUpToDate {
		t.Error("X reports up to date, but Y wrote A after it")
	}
	wantReady(t, x, "X, superseded by Y", corev1.ConditionFalse)
	if !h.observe(t, y).ResourceUpToDate {
		t.Error("Y, which wrote A last, does not report up to date")
	}
	wantReady(t, y, "Y, which wrote A last", corev1.ConditionTrue)
}

// TestLaterWriteSupersedesWhereverItsWriterPoints: Y's later record of
// instance A supersedes X's record of A whatever Y's providerConfigRef names
// now: a config of another instance, a config that does not exist, or none.
// A write stands until overwritten, so X reports neither up to date nor Ready.
func TestLaterWriteSupersedesWhereverItsWriterPoints(t *testing.T) {
	t.Parallel()
	for name, moved := range map[string]func(*v1alpha1.PasswordPolicy){
		"config of another instance": func(cr *v1alpha1.PasswordPolicy) {
			cr.Spec.ProviderConfigReference.Name = "elsewhere"
		},
		"missing config": func(cr *v1alpha1.PasswordPolicy) {
			cr.Spec.ProviderConfigReference.Name = "missing"
		},
		"no providerConfigRef": func(cr *v1alpha1.PasswordPolicy) {
			cr.Spec.ProviderConfigReference = nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			mustCreate(t, h.kube, providerConfig("elsewhere", h.f.srv.URL+"/b"))
			x := newPolicy("x", time.Hour)
			mustCreate(t, h.kube, x.DeepCopy())
			h.mustUpdate(t, x)
			save(t, h, x)
			if !h.observe(t, x).ResourceUpToDate {
				t.Fatal("X does not report up to date before Y records A")
			}

			h.clock.Step(time.Minute)
			y := newPolicy("y", 0, moved)
			mustCreate(t, h.kube, y.DeepCopy())
			y.Status.Backend = x.Status.Backend
			y.Status.AtProvider.AppliedAt = new(metav1.NewTime(h.clock.Now()))
			save(t, h, y)

			wantReady(t, x, "X before Observe", corev1.ConditionTrue)
			if h.observe(t, x).ResourceUpToDate {
				t.Error("X reports up to date, but Y recorded a later write to A")
			}
			wantReady(t, x, "X, superseded by Y", corev1.ConditionFalse)
		})
	}
}

// wantReady checks that cr's Ready condition has status, and that a False
// one is Unavailable; who names cr in the failure.
func wantReady(t *testing.T, cr *v1alpha1.PasswordPolicy, who string, status corev1.ConditionStatus) {
	t.Helper()
	c := ready(cr)
	if c.Status != status || status == corev1.ConditionFalse && c.Reason != xpv2.ReasonUnavailable {
		t.Errorf("%s: Ready = %s (%s), want %s", who, c.Status, c.Reason, status)
	}
}

// setURL points the ClusterProviderConfig name at url.
func setURL(t *testing.T, h *harness, name, url string) {
	t.Helper()
	pc := &v1alpha1.ClusterProviderConfig{}
	if err := h.kube.Get(t.Context(), kube.ObjectKey{Name: name}, pc); err != nil {
		t.Fatal(err)
	}
	pc.Spec.URL = url
	if err := h.kube.Update(t.Context(), pc); err != nil {
		t.Fatal(err)
	}
}

// TestOtherRecordsThatDoNotSupersede: X wrote instance A. Another
// PasswordPolicy's later write to another instance, or a record of A without
// a write time, says nothing of what A holds, so X stays up to date and Ready;
// a later write to A does not leave it so, nor one in the same second, even
// one made earlier within that second, nor one by a resource being deleted.
func TestOtherRecordsThatDoNotSupersede(t *testing.T) {
	t.Parallel()
	later := metav1.NewTime(epoch.Add(time.Minute))
	sameSecond := metav1.NewTime(epoch)
	for name, tc := range map[string]struct {
		backend func(h *harness) string
		at      *metav1.Time
		// xAfter is how long after epoch X writes.
		xAfter   time.Duration
		deleting bool
		upToDate bool
	}{
		"later write to another instance": {
			backend:  func(h *harness) string { return backendOf(t, h.f.srv.URL+"/b") },
			at:       &later,
			upToDate: true,
		},
		"same instance, no write time": {
			backend:  func(h *harness) string { return backendOf(t, h.f.srv.URL) },
			upToDate: true,
		},
		"later write to the same instance": {
			backend: func(h *harness) string { return backendOf(t, h.f.srv.URL) },
			at:      &later,
		},
		"same instance, write in the same second": {
			backend: func(h *harness) string { return backendOf(t, h.f.srv.URL) },
			at:      &sameSecond,
		},
		"same instance, write earlier in the same second": {
			backend: func(h *harness) string { return backendOf(t, h.f.srv.URL) },
			at:      &sameSecond,
			xAfter:  700 * time.Millisecond,
		},
		"later write to the same instance, writer being deleted": {
			backend:  func(h *harness) string { return backendOf(t, h.f.srv.URL) },
			at:       &later,
			deleting: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.clock.Step(tc.xAfter)
			x := newPolicy("x", time.Hour)
			mustCreate(t, h.kube, x.DeepCopy())
			h.mustUpdate(t, x)
			save(t, h, x)
			// The reconciler observes X as stored, its write time in whole
			// seconds; save does not refresh x.
			if err := h.kube.Get(t.Context(), kube.ObjectKeyFromObject(x), x); err != nil {
				t.Fatal(err)
			}
			wantReady(t, x, "X after its write", corev1.ConditionTrue)

			y := newPolicy("y", 0, func(cr *v1alpha1.PasswordPolicy) {
				cr.Status.Backend = tc.backend(h)
				cr.Status.AtProvider.AppliedHash = "sha256:other"
				cr.Status.AtProvider.AppliedAt = tc.at
				if tc.deleting {
					cr.Finalizers = []string{"finalizer.managedresource.crossplane.io"}
				}
			})
			mustCreate(t, h.kube, y)
			if tc.deleting {
				// The finalizer keeps it, with a deletion timestamp.
				if err := h.kube.Delete(t.Context(), y); err != nil {
					t.Fatal(err)
				}
			}
			if got := h.observe(t, x).ResourceUpToDate; got != tc.upToDate {
				t.Errorf("X up to date = %t, want %t", got, tc.upToDate)
			}
			wantReady(t, x, "X after Observe", readyWhen(tc.upToDate))
		})
	}
}

// readyWhen is the Ready status Observe leaves on a resource that it finds up
// to date or not.
func readyWhen(upToDate bool) corev1.ConditionStatus {
	if upToDate {
		return corev1.ConditionTrue
	}
	return corev1.ConditionFalse
}

// TestMoveAwayAndReturnRewrites: X writes instance A; its config moves to B,
// where Connect fails, so X keeps its record of A; Y writes A, then moves to
// C or is deleted, which leaves no record of Y's write to A; X's config
// returns to A within resync. A holds Y's policy, so X writes again.
func TestMoveAwayAndReturnRewrites(t *testing.T) {
	t.Parallel()
	leaves := map[string]func(t *testing.T, h *harness, y *v1alpha1.PasswordPolicy){
		"Y moves to C": func(t *testing.T, h *harness, y *v1alpha1.PasswordPolicy) {
			t.Helper()
			mustCreate(t, h.kube, providerConfig("c", h.f.srv.URL+"/c"))
			y.Spec.ProviderConfigReference.Name = "c"
			save(t, h, y)
			h.mustUpdate(t, y)
			save(t, h, y)
		},
		"Y is deleted": func(t *testing.T, h *harness, y *v1alpha1.PasswordPolicy) {
			t.Helper()
			if err := h.kube.Delete(t.Context(), y); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, leave := range leaves {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			x := newPolicy("x", time.Hour)
			mustCreate(t, h.kube, x.DeepCopy())
			h.mustUpdate(t, x)
			save(t, h, x)

			// No config b exists, so Connect fails and X's record of A stays.
			x.Spec.ProviderConfigReference.Name = "b"
			save(t, h, x)
			if _, err := h.conn.Connect(t.Context(), x); err == nil {
				t.Fatal("Connect to the missing config b succeeded")
			}

			h.clock.Step(time.Minute)
			y := newPolicy("y", 0, func(cr *v1alpha1.PasswordPolicy) {
				cr.Spec.ForProvider.ValidDays = new(int32(30))
			})
			mustCreate(t, h.kube, y.DeepCopy())
			h.mustUpdate(t, y)
			save(t, h, y)
			leave(t, h, y)

			x.Spec.ProviderConfigReference.Name = "default"
			save(t, h, x)
			if h.observe(t, x).ResourceUpToDate {
				t.Fatal("X reports up to date on its record of A, but Y wrote A after it")
			}
			puts := h.f.count(http.MethodPut)
			h.mustUpdate(t, x)
			if n := h.f.count(http.MethodPut) - puts; n != 1 {
				t.Errorf("X made %d PUTs to A, want 1", n)
			}
		})
	}
}

// TestUnechoedWriteSupersedes: Y writes instance A; X, older and recording
// A too, is let write over it, and Rauthy applies the write without returning
// the policy. Y's record no longer tells what A holds, and X keeps A.
func TestUnechoedWriteSupersedes(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	y := newPolicy("y", 0)
	mustCreate(t, h.kube, y.DeepCopy())
	h.mustUpdate(t, y)
	save(t, h, y)

	h.clock.Step(time.Minute)
	x := newPolicy("x", time.Hour, func(cr *v1alpha1.PasswordPolicy) {
		cr.Status.Backend = backendOf(t, h.f.srv.URL)
	})
	mustCreate(t, h.kube, x.DeepCopy())
	h.f.emptyPut = http.StatusNoContent
	puts := h.f.count(http.MethodPut)
	if err := h.update(t, x); err == nil {
		t.Fatal("Update succeeded on a PUT answered without the applied policy")
	}
	if n := h.f.count(http.MethodPut) - puts; n != 1 {
		t.Fatalf("X made %d PUTs, want the guard to let it write once", n)
	}
	save(t, h, x)
	h.f.emptyPut = 0

	wantReady(t, y, "Y before Observe", corev1.ConditionTrue)
	if h.observe(t, y).ResourceUpToDate {
		t.Error("Y reports up to date, but X wrote A after it")
	}
	wantReady(t, y, "Y, superseded by X", corev1.ConditionFalse)
	if h.observe(t, x).ResourceUpToDate {
		t.Error("X reports up to date on a write Rauthy did not confirm")
	}
	wantErr(t, h.update(t, y), passwordpolicy.ErrSingleton)
}

// TestFailedWriteSupersedes: Y writes instance A; X, older and recording A
// too, is let write over it, and Rauthy stores the policy, but X's write
// fails afterwards: the answer cannot be decoded, or X gives up waiting for
// it. X cannot tell whether A holds its policy, so it records the write as
// unconfirmed, and Y's record no longer tells what A holds.
func TestFailedWriteSupersedes(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		fail  func(f *fakeRauthy)
		class string
	}{
		"undecodable 2xx body": {fail: func(f *fakeRauthy) { f.garbledPut = true }, class: "UndecodableResponse"},
		"timeout after send":   {fail: func(f *fakeRauthy) { f.hangPut = true }, class: "Timeout"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			checkFailedWriteSupersedes(t, tc.fail, tc.class)
		})
	}
}

func checkFailedWriteSupersedes(t *testing.T, fail func(f *fakeRauthy), class string) {
	t.Helper()
	h := newHarness(t)
	y := newPolicy("y", 0)
	mustCreate(t, h.kube, y.DeepCopy())
	h.mustUpdate(t, y)
	save(t, h, y)

	h.clock.Step(time.Minute)
	backend := backendOf(t, h.f.srv.URL)
	x := newPolicy("x", time.Hour, func(cr *v1alpha1.PasswordPolicy) {
		cr.Status.Backend = backend
		cr.Spec.ForProvider.LengthMin = 20
	})
	mustCreate(t, h.kube, x.DeepCopy())
	e := h.connect(t, x)
	fail(h.f)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	_, err := e.Update(ctx, x)
	if err == nil {
		t.Fatal("Update succeeded, want the failed write reported")
	}
	wantFailureClass(t, err, class)
	if p := h.f.stored(); p == nil || p.LengthMin != 20 || h.f.count(http.MethodPut) != 2 {
		t.Fatalf("Rauthy saw %d PUTs and holds %+v, want X's policy stored after Y's",
			h.f.count(http.MethodPut), p)
	}
	at := x.Status.AtProvider
	if x.Status.Backend != backend || at.AppliedAt == nil || !at.AppliedAt.Time.Equal(epoch.Add(time.Minute)) {
		t.Errorf("failed write not recorded: atProvider %+v, backend %q", at, x.Status.Backend)
	}
	if at.AppliedHash != "" || at.AppliedGeneration != 0 || at.Policy != nil {
		t.Errorf("failed write recorded as confirmed: atProvider %+v", at)
	}
	// The reconciler persists status after a failed Update too.
	save(t, h, x)

	wantReady(t, y, "Y before Observe", corev1.ConditionTrue)
	if h.observe(t, y).ResourceUpToDate {
		t.Error("Y reports up to date, but X may have written A after it")
	}
	wantReady(t, y, "Y, superseded by X", corev1.ConditionFalse)
	if h.observe(t, x).ResourceUpToDate {
		t.Error("X reports up to date on a write that failed")
	}
}

// TestUpdateRecordsTheGeneration: a write after a spec edit records the
// generation the edit made, so the resource is up to date at it and no longer
// after a later edit.
func TestUpdateRecordsTheGeneration(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	cr := newPolicy("default", 0)
	mustCreate(t, h.kube, cr.DeepCopy())
	h.mustUpdate(t, cr)
	save(t, h, cr)

	cr.Spec.ForProvider.ValidDays = new(int32(30))
	save(t, h, cr)
	if cr.Generation < 1 {
		t.Fatalf("generation = %d after a spec edit, want at least 1", cr.Generation)
	}
	h.mustUpdate(t, cr)
	save(t, h, cr)
	if got := cr.Status.AtProvider.AppliedGeneration; got != cr.Generation {
		t.Errorf("appliedGeneration = %d, want %d", got, cr.Generation)
	}
	if !h.observe(t, cr).ResourceUpToDate {
		t.Error("not up to date right after a write of the current generation")
	}

	// An edit away and back leaves the request as written but bumps the
	// generation, so only the generation tells the write is older.
	cr.Spec.ForProvider.ValidDays = new(int32(60))
	save(t, h, cr)
	cr.Spec.ForProvider.ValidDays = new(int32(30))
	save(t, h, cr)
	if h.observe(t, cr).ResourceUpToDate {
		t.Error("up to date after spec edits made since the write")
	}
}

// save stores cr's spec and status in the fake API server, as the reconciler
// and the user would, and bumps the generation when the spec changes, as the
// API server does; cr gets the stored generation.
func save(t *testing.T, h *harness, cr *v1alpha1.PasswordPolicy) {
	t.Helper()
	stored := &v1alpha1.PasswordPolicy{}
	if err := h.kube.Get(t.Context(), kube.ObjectKeyFromObject(cr), stored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stored.Spec, cr.Spec) {
		stored.Generation++
	}
	stored.Spec = *cr.Spec.DeepCopy()
	stored.Status = *cr.Status.DeepCopy()
	if err := h.kube.Update(t.Context(), stored); err != nil {
		t.Fatal(err)
	}
	cr.Generation = stored.Generation
}
