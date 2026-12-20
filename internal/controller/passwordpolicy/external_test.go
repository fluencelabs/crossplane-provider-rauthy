package passwordpolicy_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	xpv2 "github.com/crossplane/crossplane/apis/v2/core/v2"
	"github.com/fluencelabs/rauthy-go"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kube "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
)

// TestUpdateWritesTheWholePolicy: the PUT carries every field, null for
// each requirement the spec omits, and the write is recorded in status.
func TestUpdateWritesTheWholePolicy(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	cr := newPolicy("default", 0, func(cr *v1alpha1.PasswordPolicy) {
		cr.Spec.ForProvider.ValidDays = new(int32(90))
	})
	h.mustUpdate(t, cr)

	if n := h.f.count(http.MethodPut); n != 1 {
		t.Fatalf("%d PUTs, want 1", n)
	}
	body := h.f.lastBody()
	want := map[string]string{
		"length_min": "12", "length_max": "64", "include_lower_case": "null", "include_upper_case": "null",
		"include_digits": "1", "include_special": "null", "valid_days": "90", "not_recently_used": "null",
	}
	for _, k := range policyFields() {
		if got := string(body[k]); got != want[k] {
			t.Errorf("PUT body %s = %q, want %q", k, got, want[k])
		}
	}
	if len(body) != len(want) {
		t.Errorf("PUT body has %d keys, want %d: %v", len(body), len(want), body)
	}

	at := cr.Status.AtProvider
	if !strings.HasPrefix(at.AppliedHash, "sha256:") || len(at.AppliedHash) != len("sha256:")+64 {
		t.Errorf("appliedHash = %q, want sha256:<64 hex>", at.AppliedHash)
	}
	if at.AppliedAt == nil || !at.AppliedAt.Time.Equal(epoch) {
		t.Errorf("appliedAt = %v, want %v", at.AppliedAt, epoch)
	}
	if at.Policy == nil || at.Policy.LengthMin != 12 || at.Policy.ValidDays == nil || *at.Policy.ValidDays != 90 {
		t.Errorf("atProvider.policy = %+v, want the echoed policy", at.Policy)
	}
	if !strings.HasPrefix(cr.Status.Backend, "sha256:") {
		t.Errorf("status.backend = %q, want the backend identity", cr.Status.Backend)
	}
	if c := ready(cr); c.Status != corev1.ConditionTrue {
		t.Errorf("Ready = %v, want True", c)
	}
}

// TestObserveUpToDate: a written policy is up to date while it is the
// current spec, written to the current backend, less than resync ago.
func TestObserveUpToDate(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		change func(h *harness, cr *v1alpha1.PasswordPolicy)
		want   bool
	}{
		"just written": {change: func(*harness, *v1alpha1.PasswordPolicy) {}, want: true},
		"just before resync": {
			change: func(h *harness, _ *v1alpha1.PasswordPolicy) { h.clock.Step(testResync - time.Second) },
			want:   true,
		},
		"resync elapsed": {
			change: func(h *harness, _ *v1alpha1.PasswordPolicy) { h.clock.Step(testResync) },
			want:   false,
		},
		"written in the future": {
			change: func(h *harness, _ *v1alpha1.PasswordPolicy) { h.clock.Step(-time.Minute) },
			want:   false,
		},
		"spec changed": {
			change: func(_ *harness, cr *v1alpha1.PasswordPolicy) { cr.Spec.ForProvider.ValidDays = new(int32(30)) },
			want:   false,
		},
		"requirement dropped": {
			change: func(_ *harness, cr *v1alpha1.PasswordPolicy) { cr.Spec.ForProvider.IncludeDigits = nil },
			want:   false,
		},
		"backend changed": {
			change: func(h *harness, _ *v1alpha1.PasswordPolicy) {
				pc := providerConfig("default", h.f.srv.URL+"/other")
				if err := h.kube.Update(context.Background(), withVersion(h, pc)); err != nil {
					panic(err)
				}
			},
			want: false,
		},
		"never written": {
			change: func(_ *harness, cr *v1alpha1.PasswordPolicy) {
				cr.Status.AtProvider = v1alpha1.PasswordPolicyObservation{}
			},
			want: false,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			cr := newPolicy("default", 0)
			if o := h.observe(t, cr); !o.ResourceExists || o.ResourceUpToDate {
				t.Fatalf("before the first write: %+v, want existing and not up to date", o)
			}
			h.mustUpdate(t, cr)
			tc.change(h, cr)

			o := h.observe(t, cr)
			if !o.ResourceExists || o.ResourceUpToDate != tc.want {
				t.Errorf("Observe = %+v, want existing and up to date %t", o, tc.want)
			}
			wantReady := corev1.ConditionFalse
			if tc.want {
				wantReady = corev1.ConditionTrue
			}
			if c := ready(cr); c.Status != wantReady {
				t.Errorf("Ready = %v, want %s", c, wantReady)
			}
		})
	}
}

func withVersion(h *harness, pc *v1alpha1.ClusterProviderConfig) *v1alpha1.ClusterProviderConfig {
	cur := &v1alpha1.ClusterProviderConfig{}
	if err := h.kube.Get(context.Background(), kube.ObjectKey{Name: pc.Name}, cur); err != nil {
		panic(err)
	}
	pc.ResourceVersion = cur.ResourceVersion
	return pc
}

// TestBackendChangeRewrites: after the config moves to another Rauthy, the
// next write goes there and status records the new backend.
func TestBackendChangeRewrites(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	cr := newPolicy("default", 0)
	h.mustUpdate(t, cr)
	first := cr.Status.Backend

	if err := h.kube.Update(context.Background(),
		withVersion(h, providerConfig("default", h.f.srv.URL+"/other"))); err != nil {
		t.Fatal(err)
	}
	h.mustUpdate(t, cr)
	if cr.Status.Backend == first {
		t.Error("status.backend did not change with the config's URL")
	}
	if o := h.observe(t, cr); !o.ResourceUpToDate {
		t.Error("not up to date after writing to the new backend")
	}
}

// TestEchoMismatch: when Rauthy applies something else than was sent, the
// resource is not Available and names the fields, but is not rewritten on
// every poll.
func TestEchoMismatch(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.f.echo = func(p rauthy.PasswordPolicy) rauthy.PasswordPolicy {
		p.LengthMin, p.IncludeDigits = 10, nil
		return p
	}
	cr := newPolicy("default", 0)
	h.mustUpdate(t, cr)

	const msg = "differs from the spec in lengthMin, includeDigits"
	if c := ready(cr); c.Status != corev1.ConditionFalse || !strings.Contains(c.Message, msg) {
		t.Errorf("after Update: Ready = %+v, want False naming the fields", c)
	}
	if p := cr.Status.AtProvider.Policy; p == nil || p.LengthMin != 10 || p.IncludeDigits != nil {
		t.Errorf("atProvider.policy = %+v, want what Rauthy returned", p)
	}
	o := h.observe(t, cr)
	if !o.ResourceUpToDate {
		t.Error("Observe asks for another write of the same spec before resync")
	}
	if c := ready(cr); c.Status != corev1.ConditionFalse || !strings.Contains(c.Message, msg) {
		t.Errorf("after Observe: Ready = %+v, want False naming the fields", c)
	}
}

// TestRepeatedWriteIsIdentical: a resync sends the same body again.
func TestRepeatedWriteIsIdentical(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	cr := newPolicy("default", 0)
	h.mustUpdate(t, cr)
	first, hash := h.f.lastBody(), cr.Status.AtProvider.AppliedHash
	h.clock.Step(testResync)
	h.mustUpdate(t, cr)
	a, _ := json.Marshal(first)
	b, _ := json.Marshal(h.f.lastBody())
	if string(a) != string(b) || cr.Status.AtProvider.AppliedHash != hash {
		t.Errorf("resync wrote %s (hash %s), first write %s (hash %s)", b, cr.Status.AtProvider.AppliedHash, a, hash)
	}
	if !cr.Status.AtProvider.AppliedAt.Time.Equal(epoch.Add(testResync)) {
		t.Errorf("appliedAt = %v, want the resync time", cr.Status.AtProvider.AppliedAt)
	}
}

// TestManagementPolicies: Observe admits exactly the sets the CRD admits:
// [*] or [] (pause), or Observe and Update with any of Create and
// LateInitialize, and Delete only with Create.
func TestManagementPolicies(t *testing.T) {
	t.Parallel()
	const (
		all = xpv2.ManagementActionAll
		o   = xpv2.ManagementActionObserve
		u   = xpv2.ManagementActionUpdate
		c   = xpv2.ManagementActionCreate
		li  = xpv2.ManagementActionLateInitialize
		d   = xpv2.ManagementActionDelete
	)
	cases := map[string]struct {
		policies xpv2.ManagementPolicies
		ok       bool
	}{
		"all":                            {xpv2.ManagementPolicies{all}, true},
		"all twice":                      {xpv2.ManagementPolicies{all, all}, true},
		"none, paused":                   {xpv2.ManagementPolicies{}, true},
		"observe+update":                 {xpv2.ManagementPolicies{o, u}, true},
		"update+observe":                 {xpv2.ManagementPolicies{u, o}, true},
		"observe+update+create":          {xpv2.ManagementPolicies{o, u, c}, true},
		"observe+update+lateinit":        {xpv2.ManagementPolicies{o, u, li}, true},
		"observe+update+create+delete":   {xpv2.ManagementPolicies{o, u, c, d}, true},
		"all but all":                    {xpv2.ManagementPolicies{o, u, c, li, d}, true},
		"observe only":                   {xpv2.ManagementPolicies{o}, false},
		"update only":                    {xpv2.ManagementPolicies{u}, false},
		"everything but update":          {xpv2.ManagementPolicies{o, c, d, li}, false},
		"observe+update+delete":          {xpv2.ManagementPolicies{o, u, d}, false},
		"observe+update+lateinit+delete": {xpv2.ManagementPolicies{o, u, li, d}, false},
		"all+observe":                    {xpv2.ManagementPolicies{all, o}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			cr := newPolicy("default", 0, func(cr *v1alpha1.PasswordPolicy) {
				cr.Spec.ManagementPolicies = tc.policies
			})
			_, err := h.connect(t, cr).Observe(context.Background(), cr)
			if tc.ok != (err == nil) {
				t.Fatalf("Observe error = %v, want refused %t", err, !tc.ok)
			}
			if !tc.ok {
				if !strings.Contains(err.Error(), "are not supported") {
					t.Errorf("error = %v, want it to say the policies are not supported", err)
				}
				if c := ready(cr); c.Status != corev1.ConditionFalse {
					t.Errorf("Ready = %v, want False", c)
				}
			}
		})
	}
}

// TestUpdateFailureKeepsTheRecord: a PUT that Rauthy refuses fails Update,
// leaves the record of the earlier write as it was, and leaves the resource
// due for another write.
func TestUpdateFailureKeepsTheRecord(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			cr := newPolicy("default", 0)
			h.mustUpdate(t, cr)
			before := cr.Status.AtProvider.DeepCopy()

			cr.Spec.ForProvider.ValidDays = new(int32(30))
			h.f.failPut = status
			if err := h.update(t, cr); err == nil {
				t.Fatal("Update succeeded, want the refused PUT reported")
			}
			if !reflect.DeepEqual(&cr.Status.AtProvider, before) {
				t.Errorf("atProvider = %+v, want the earlier write %+v", cr.Status.AtProvider, *before)
			}
			if o := h.observe(t, cr); o.ResourceUpToDate {
				t.Error("Observe reports up to date after a failed write")
			}
		})
	}
}

// TestConnectionSecretRefused: a PasswordPolicy publishes nothing, so asking
// it to is an error rather than silently ignored.
func TestConnectionSecretRefused(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	cr := newPolicy("default", 0, func(cr *v1alpha1.PasswordPolicy) {
		cr.Spec.WriteConnectionSecretToReference = &xpv2.LocalSecretReference{Name: "policy"}
	})
	_, err := h.connect(t, cr).Observe(context.Background(), cr)
	if err == nil || !strings.Contains(err.Error(), "writeConnectionSecretToRef is not supported") {
		t.Fatalf("Observe error = %v, want writeConnectionSecretToRef refused", err)
	}
	if n := h.f.count(http.MethodPut); n != 0 {
		t.Errorf("%d PUTs, want none", n)
	}
}

// TestDeleteLeavesRauthyAlone: a deleted resource is gone as soon as it is
// observed, without its config, its usage or any request to Rauthy.
func TestDeleteLeavesRauthyAlone(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	cr := newPolicy("default", 0, func(cr *v1alpha1.PasswordPolicy) {
		cr.Spec.ProviderConfigReference.Name = "gone"
		now := metav1.NewTime(epoch)
		cr.DeletionTimestamp = &now
	})
	e := h.connect(t, cr)
	o, err := e.Observe(context.Background(), cr)
	if err != nil || o.ResourceExists {
		t.Fatalf("Observe = %+v, %v; want gone", o, err)
	}
	if _, err = e.Delete(context.Background(), cr); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if n := h.usage.n.Load(); n != 0 {
		t.Errorf("usage tracked %d times while deleting, want none", n)
	}
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	if len(h.f.calls) != 0 {
		t.Errorf("Rauthy saw %v, want nothing", h.f.calls)
	}
}

// TestCreateRefused: Create is never called, since the policy always exists;
// if it were, it does nothing.
func TestCreateRefused(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	cr := newPolicy("default", 0)
	if _, err := h.connect(t, cr).Create(context.Background(), cr); err == nil {
		t.Error("Create succeeded, want an error")
	}
	if n := h.f.count(http.MethodPut); n != 0 {
		t.Errorf("%d PUTs, want none", n)
	}
}

// TestConnectTracksUsage: Connect records the usage once.
func TestConnectTracksUsage(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.connect(t, newPolicy("default", 0))
	if n := h.usage.n.Load(); n != 1 {
		t.Errorf("usage tracked %d times, want 1", n)
	}
}

// TestUpdateEmptyEcho: a PUT answered 2xx without a body did not confirm the
// policy Rauthy applied, so the write is not recorded and the resource
// retries.
func TestUpdateEmptyEcho(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusOK, http.StatusNoContent} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.f.emptyPut = status
			cr := newPolicy("default", 0)
			if err := h.update(t, cr); err == nil {
				t.Fatal("Update succeeded on a PUT answered without the applied policy")
			}
			at := cr.Status.AtProvider
			if at.AppliedHash != "" || at.AppliedAt != nil || at.Policy != nil || cr.Status.Backend != "" {
				t.Errorf("unconfirmed write recorded: atProvider %+v, backend %q", at, cr.Status.Backend)
			}
		})
	}
}
