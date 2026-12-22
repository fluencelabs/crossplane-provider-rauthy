package passwordpolicy_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fluencelabs/rauthy-go"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/rauthyconn"
)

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
