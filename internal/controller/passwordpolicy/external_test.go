package passwordpolicy_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	xpv2 "github.com/crossplane/crossplane/apis/v2/core/v2"
	"github.com/fluencelabs/rauthy-go"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kube "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/rauthyconn"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/crdadmit"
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

// TestManagementPoliciesMatchTheCRD: for every subset of the management
// actions, in either order, Observe refuses exactly the sets the CRD's CEL
// rules refuse, so no admitted resource fails at reconcile and no set the
// controller handles is kept out by admission.
func TestManagementPoliciesMatchTheCRD(t *testing.T) {
	t.Parallel()
	crd := filepath.Join("..", "..", "..", "package", "crds", "rauthy.fluence.dev_passwordpolicies.yaml")
	s := crdadmit.Schema(t, crd)
	actions := []xpv2.ManagementAction{
		xpv2.ManagementActionAll,
		xpv2.ManagementActionObserve,
		xpv2.ManagementActionCreate,
		xpv2.ManagementActionUpdate,
		xpv2.ManagementActionLateInitialize,
		xpv2.ManagementActionDelete,
	}
	h := newHarness(t)
	for set := range 1 << len(actions) {
		var p xpv2.ManagementPolicies
		for i, a := range actions {
			if set&(1<<i) != 0 {
				p = append(p, a)
			}
		}
		checkPolicies(t, h, s, p)
		reversed := slices.Clone(p)
		slices.Reverse(reversed)
		checkPolicies(t, h, s, reversed)
	}
}

// TestManagementPoliciesExpected: the sets the provider is meant to take are
// admitted by the CRD and observed, and the rest are refused by both. The
// exhaustive test above checks only that the two agree.
func TestManagementPoliciesExpected(t *testing.T) {
	t.Parallel()
	crd := filepath.Join("..", "..", "..", "package", "crds", "rauthy.fluence.dev_passwordpolicies.yaml")
	s := crdadmit.Schema(t, crd)
	h := newHarness(t)
	for _, tc := range []struct {
		p    xpv2.ManagementPolicies
		want bool
	}{
		{p: xpv2.ManagementPolicies{}, want: true},
		{p: xpv2.ManagementPolicies{xpv2.ManagementActionAll}, want: true},
		{p: xpv2.ManagementPolicies{xpv2.ManagementActionAll, xpv2.ManagementActionAll}, want: true},
		{p: xpv2.ManagementPolicies{xpv2.ManagementActionObserve, xpv2.ManagementActionUpdate}, want: true},
		{p: xpv2.ManagementPolicies{
			xpv2.ManagementActionObserve, xpv2.ManagementActionUpdate, xpv2.ManagementActionLateInitialize,
		}, want: true},
		{p: xpv2.ManagementPolicies{
			xpv2.ManagementActionObserve, xpv2.ManagementActionUpdate,
			xpv2.ManagementActionCreate, xpv2.ManagementActionDelete,
		}, want: true},
		{p: xpv2.ManagementPolicies{
			xpv2.ManagementActionObserve, xpv2.ManagementActionUpdate, xpv2.ManagementActionCreate,
		}, want: true},
		{p: xpv2.ManagementPolicies{
			xpv2.ManagementActionObserve, xpv2.ManagementActionUpdate, xpv2.ManagementActionCreate,
			xpv2.ManagementActionLateInitialize, xpv2.ManagementActionDelete,
		}, want: true},
		{p: xpv2.ManagementPolicies{
			xpv2.ManagementActionObserve, xpv2.ManagementActionCreate,
			xpv2.ManagementActionUpdate, xpv2.ManagementActionLateInitialize,
		}, want: true},
		{p: xpv2.ManagementPolicies{
			xpv2.ManagementActionDelete, xpv2.ManagementActionLateInitialize, xpv2.ManagementActionUpdate,
			xpv2.ManagementActionCreate, xpv2.ManagementActionObserve,
		}, want: true},
		{p: xpv2.ManagementPolicies{
			xpv2.ManagementActionObserve, xpv2.ManagementActionUpdate, xpv2.ManagementActionDelete,
		}},
		{p: xpv2.ManagementPolicies{
			xpv2.ManagementActionObserve, xpv2.ManagementActionUpdate,
			xpv2.ManagementActionLateInitialize, xpv2.ManagementActionDelete,
		}},
		{p: xpv2.ManagementPolicies{xpv2.ManagementActionAll, xpv2.ManagementActionObserve}},
		{p: xpv2.ManagementPolicies{xpv2.ManagementActionObserve}},
		{p: xpv2.ManagementPolicies{xpv2.ManagementActionUpdate}},
		{p: xpv2.ManagementPolicies{
			xpv2.ManagementActionObserve, xpv2.ManagementActionCreate,
			xpv2.ManagementActionDelete, xpv2.ManagementActionLateInitialize,
		}},
	} {
		if got := admitted(t, s, tc.p); got != tc.want {
			t.Errorf("%v: CRD admits %t, want %t", tc.p, got, tc.want)
		}
		cr := newPolicy("default", 0, func(cr *v1alpha1.PasswordPolicy) { cr.Spec.ManagementPolicies = tc.p })
		if _, err := h.connect(t, cr).Observe(context.Background(), cr); (err == nil) != tc.want {
			t.Errorf("%v: Observe error = %v, want accepted %t", tc.p, err, tc.want)
		}
	}
}

// admitted tells whether the CRD schema s admits a PasswordPolicy with p.
func admitted(t *testing.T, s *apiextensionsv1.JSONSchemaProps, p xpv2.ManagementPolicies) bool {
	t.Helper()
	listed := make([]any, len(p))
	for i, a := range p {
		listed[i] = string(a)
	}
	obj := map[string]any{
		"apiVersion": "rauthy.fluence.dev/v1alpha1",
		"kind":       "PasswordPolicy",
		"metadata":   map[string]any{"name": "default", "namespace": "rauthy"},
		"spec": map[string]any{
			"forProvider":        map[string]any{"lengthMin": int64(8), "lengthMax": int64(128)},
			"managementPolicies": listed,
		},
	}
	return len(crdadmit.Validate(t, s, obj, nil)) == 0
}

// checkPolicies compares what the CRD and Observe say about p.
func checkPolicies(t *testing.T, h *harness, s *apiextensionsv1.JSONSchemaProps, p xpv2.ManagementPolicies) {
	t.Helper()
	ok := admitted(t, s, p)
	cr := newPolicy("default", 0, func(cr *v1alpha1.PasswordPolicy) { cr.Spec.ManagementPolicies = p })
	_, err := h.connect(t, cr).Observe(context.Background(), cr)
	if ok != (err == nil) {
		t.Errorf("%v: admitted %t, but Observe error = %v", p, ok, err)
		return
	}
	if err == nil {
		return
	}
	if !strings.Contains(err.Error(), "are not supported") {
		t.Errorf("%v: error = %v, want it to say the policies are not supported", p, err)
	}
	if c := ready(cr); c.Status != corev1.ConditionFalse {
		t.Errorf("%v: Ready = %v, want False", p, c)
	}
}

// TestUpdateFailureRecordsAnUnconfirmedWrite: a PUT that fails other than
// by a 4xx fails Update and replaces the record of the earlier write with one
// of a write at this time that is not confirmed: Rauthy may have stored the
// policy before failing. A 3xx counts too: the client refuses to follow its
// Location, both a redirect that keeps the method (307, 308) and one that
// would turn the PUT into a GET (303), so the write is not sent elsewhere,
// and it cannot tell what was stored behind it. The resource stays due for
// another write.
func TestUpdateFailureRecordsAnUnconfirmedWrite(t *testing.T) {
	t.Parallel()
	for _, status := range []int{
		http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect,
		http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable,
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			cr := newPolicy("default", 0)
			h.mustUpdate(t, cr)

			h.clock.Step(time.Minute)
			cr.Spec.ForProvider.ValidDays = new(int32(30))
			h.f.failPut = status
			puts := h.f.count(http.MethodPut)
			err := h.update(t, cr)
			if n := h.f.count(http.MethodPut) - puts; n != 1 {
				t.Errorf("%d PUTs reached the policy endpoint, want 1", n)
			}
			if n := h.f.redirects(); n != 0 {
				t.Errorf("%d requests followed the redirect, want none", n)
			}
			if apiErr, ok := errors.AsType[*rauthy.APIError](err); !ok || apiErr.StatusCode != status {
				t.Fatalf("Update error = %v, want APIError with status %d", err, status)
			}
			want := v1alpha1.PasswordPolicyObservation{AppliedAt: new(metav1.NewTime(epoch.Add(time.Minute)))}
			if !reflect.DeepEqual(cr.Status.AtProvider, want) {
				t.Errorf("atProvider = %+v, want an unconfirmed write %+v", cr.Status.AtProvider, want)
			}
			if b := backendOf(t, h.f.srv.URL); cr.Status.Backend != b {
				t.Errorf("backend = %q, want %q", cr.Status.Backend, b)
			}
			if o := h.observe(t, cr); o.ResourceUpToDate {
				t.Error("Observe reports up to date after a failed write")
			}
		})
	}
}

// TestRefusedWriteKeepsTheRecord: a PUT Rauthy answers with a 4xx fails
// Update and leaves status as it was: Rauthy almost always checks the API
// key and the payload before it stores anything (a rare 400 after storing is
// documented in the README), and the client makes one attempt. A resource
// that had recorded an earlier write to this same instance keeps that record;
// one that had none still has none. A record of another instance is dropped
// whatever the answer (TestRefusedMoveDropsTheRecord).
func TestRefusedWriteKeepsTheRecord(t *testing.T) {
	t.Parallel()
	for _, status := range []int{
		http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests,
	} {
		for name, earlier := range map[string]bool{"earlier record": true, "no record": false} {
			t.Run(http.StatusText(status)+"/"+name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t)
				cr := newPolicy("default", 0)
				if earlier {
					h.mustUpdate(t, cr)
				}
				before := *cr.Status.DeepCopy()

				h.clock.Step(time.Minute)
				cr.Spec.ForProvider.ValidDays = new(int32(30))
				h.f.failPut = status
				if err := h.update(t, cr); err == nil {
					t.Fatal("Update succeeded, want the refused PUT reported")
				}
				if cr.Status.Backend != before.Backend {
					t.Errorf("backend = %q, want %q as before the refused write", cr.Status.Backend, before.Backend)
				}
				if !reflect.DeepEqual(cr.Status.AtProvider, before.AtProvider) {
					t.Errorf("atProvider = %+v, want %+v as before the refused write",
						cr.Status.AtProvider, before.AtProvider)
				}
			})
		}
	}
}

// TestFailedWriteNamesNoAddress: Update's error, which the resource shows,
// names no address or host of the Rauthy instance, though the transport's
// error does: a refused connection names the IP and port dialled, a failed
// lookup the host and the resolver, and a refused redirect where it pointed.
// The provider log has the cause, and the write is recorded as unconfirmed
// as before.
func TestFailedWriteNamesNoAddress(t *testing.T) {
	t.Parallel()
	const refusingURL = "http://127.0.0.1:1"
	lookupErr := fmt.Errorf(
		"PUT /password_policy: %w",
		&url.Error{Op: "Put", URL: "/password_policy", Err: &net.OpError{
			Op: "dial", Net: "tcp",
			Err: &net.DNSError{Err: "no such host", Name: "rauthy.internal", Server: "10.96.0.10:53", IsNotFound: true},
		}},
	)
	for name, tc := range map[string]struct {
		// fail makes the next PUT fail and returns the URL written to and
		// what the error must not name.
		fail func(t *testing.T, h *harness) (string, []string)
		// class is the failure class the error shows; empty for an answer.
		class string
		// api, when set, replaces the Rauthy client.
		api func(context.Context, rauthy.PasswordPolicy) (*rauthy.PasswordPolicy, error)
	}{
		"connection refused": {fail: func(t *testing.T, h *harness) (string, []string) {
			t.Helper()
			if err := h.kube.Update(t.Context(), withVersion(h, providerConfig("default", refusingURL))); err != nil {
				t.Fatal(err)
			}
			return refusingURL, []string{"127.0.0.1", "127.0.0.1:1"}
		}, class: "ConnectionRefused"},
		"lookup failed": {
			fail: func(_ *testing.T, h *harness) (string, []string) {
				return h.f.srv.URL, []string{"rauthy.internal", "10.96.0.10"}
			},
			api:   func(context.Context, rauthy.PasswordPolicy) (*rauthy.PasswordPolicy, error) { return nil, lookupErr },
			class: "DNSFailure",
		},
		"redirect refused": {fail: func(_ *testing.T, h *harness) (string, []string) {
			h.f.failPut = http.StatusTemporaryRedirect
			return h.f.srv.URL, []string{strings.TrimPrefix(h.f.srv.URL, "http://")}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			target, hidden := tc.fail(t, h)
			cr := newPolicy("default", 0)
			e := h.connect(t, cr)
			if tc.api != nil {
				passwordpolicy.SetAPI(e, tc.api)
			}
			_, err := e.Update(t.Context(), cr)
			checkNoAddress(t, h, cr, err, target, hidden, tc.class)
		})
	}
}

// checkNoAddress checks that err, from a write to target that failed, shows
// the failure class, or a refused redirect when class is empty, names
// none of hidden, that the provider log names each, and that the write is
// recorded as unconfirmed.
func checkNoAddress(
	t *testing.T, h *harness, cr *v1alpha1.PasswordPolicy, err error, target string, hidden []string, class string,
) {
	t.Helper()
	if err == nil {
		t.Fatal("Update succeeded, want the failed write reported")
	}
	if class != "" {
		wantFailureClass(t, err, class)
	} else if apiErr, ok := errors.AsType[*rauthy.APIError](err); !ok || apiErr.StatusCode/100 != 3 {
		t.Errorf("error = %v, want a refused redirect", err)
	}
	for _, s := range hidden {
		if strings.Contains(err.Error(), s) {
			t.Errorf("Update error %q names %q", err, s)
		}
		if !h.log.loggedContaining("error", s) {
			t.Errorf("the provider log does not name %q", s)
		}
	}
	want := v1alpha1.PasswordPolicyObservation{AppliedAt: new(metav1.NewTime(epoch))}
	if !reflect.DeepEqual(cr.Status.AtProvider, want) {
		t.Errorf("atProvider = %+v, want an unconfirmed write %+v", cr.Status.AtProvider, want)
	}
	if b := backendOf(t, target); cr.Status.Backend != b {
		t.Errorf("backend = %q, want %q", cr.Status.Backend, b)
	}
}

// TestRefusedWriteErrorIsRauthys: a 4xx stays a client error and shows
// Rauthy's status and code, not its message; the fake's 400 has an empty body,
// so here there is only the status.
func TestRefusedWriteErrorIsRauthys(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	cr := newPolicy("default", 0)
	h.f.failPut = http.StatusBadRequest
	err := h.update(t, cr)
	apiErr, ok := errors.AsType[*rauthy.APIError](err)
	if !ok || apiErr.StatusCode != http.StatusBadRequest || !rauthyconn.IsClientError(err) {
		t.Fatalf("Update error = %v, want Rauthy's 400", err)
	}
	if !strings.HasSuffix(err.Error(), apiErr.Error()) {
		t.Errorf("Update error = %q, want it to end in Rauthy's %q", err, apiErr)
	}
	if cr.Status.Backend != "" || !reflect.DeepEqual(cr.Status.AtProvider, v1alpha1.PasswordPolicyObservation{}) {
		t.Errorf("a refused write was recorded: backend %q, atProvider %+v", cr.Status.Backend, cr.Status.AtProvider)
	}
}

// TestRefusedWriteHidesItsMessage: a 4xx whose body carries a message, under
// one of Rauthy's codes or under none, as from a proxy in front of Rauthy,
// stays a client error and is not recorded; Update's error keeps the status,
// and the code when it is Rauthy's, but neither the message nor the host it
// names, which only the provider log gets.
func TestRefusedWriteHidesItsMessage(t *testing.T) {
	t.Parallel()
	// The host has no port: rauthy-go cuts a 400's message at its first colon.
	const host = "rauthy-db.auth.svc.cluster.local"
	for name, tc := range map[string]struct {
		status int
		body   string
		// code is the error code Update's error keeps.
		code string
	}{
		"Rauthy code with a message naming a host": {
			status: http.StatusBadRequest,
			body:   `{"error":"BadRequest","message":"cannot reach ` + host + ` for the policy"}`,
			code:   "BadRequest",
		},
		"no code, a proxy's message naming a host": {
			status: http.StatusForbidden,
			body:   `{"message":"denied by the proxy in front of ` + host + `"}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			cr := newPolicy("default", 0)
			h.f.failPut, h.f.failBody = tc.status, tc.body
			err := h.update(t, cr)
			apiErr, ok := errors.AsType[*rauthy.APIError](err)
			if !ok || apiErr.StatusCode != tc.status || apiErr.ErrorCode != tc.code || !rauthyconn.IsClientError(err) {
				t.Fatalf("Update error = %v, want a client error with status %d and code %q", err, tc.status, tc.code)
			}
			for _, s := range []string{host, "cannot reach", "denied by the proxy"} {
				if strings.Contains(err.Error(), s) {
					t.Errorf("Update error %q names %q", err, s)
				}
			}
			if !h.log.loggedContaining("error", host) {
				t.Errorf("the provider log does not name %q", host)
			}
			unrecorded := v1alpha1.PasswordPolicyObservation{}
			if cr.Status.Backend != "" || !reflect.DeepEqual(cr.Status.AtProvider, unrecorded) {
				t.Errorf("a refused write was recorded: backend %q, atProvider %+v",
					cr.Status.Backend, cr.Status.AtProvider)
			}
		})
	}
}

// TestObserveListFails: when Observe cannot list PasswordPolicies to tell
// whether another one wrote since, it fails, and a resource that was
// Available is no longer.
func TestObserveListFails(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	cr := newPolicy("default", 0)
	h.mustUpdate(t, cr)
	if c := ready(cr); c.Status != corev1.ConditionTrue {
		t.Fatalf("after Update: Ready = %v, want True", c)
	}
	h.intercept(
		interceptor.Funcs{List: func(context.Context, kube.WithWatch, kube.ObjectList, ...kube.ListOption) error {
			return errors.New("etcd is down")
		}},
	)
	_, err := h.connect(t, cr).Observe(context.Background(), cr)
	if err == nil || !strings.Contains(err.Error(), "cannot list PasswordPolicies") {
		t.Errorf("Observe = %v, want it to say it cannot list PasswordPolicies", err)
	}
	if c := ready(cr); c.Status != corev1.ConditionFalse {
		t.Errorf("Ready = %v, want False", c)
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
	_, err := h.connect(t, cr).Create(context.Background(), cr)
	if err == nil || !strings.Contains(err.Error(), "a PasswordPolicy never creates") {
		t.Errorf("Create error = %v, want it to say a PasswordPolicy never creates", err)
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
// policy Rauthy applied. The write is recorded with its time and backend, so
// other PasswordPolicies see it, but without a hash or a policy, so the
// resource retries.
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
			if at.AppliedHash != "" || at.Policy != nil {
				t.Errorf("unconfirmed write recorded as confirmed: atProvider %+v", at)
			}
			recorded := at.AppliedAt != nil && at.AppliedAt.Time.Equal(epoch)
			if !recorded || cr.Status.Backend != backendOf(t, h.f.srv.URL) {
				t.Errorf("accepted write not recorded: atProvider %+v, backend %q", at, cr.Status.Backend)
			}
			if o := h.observe(t, cr); o.ResourceUpToDate {
				t.Error("Observe reports up to date after an unconfirmed write")
			}
		})
	}
}
