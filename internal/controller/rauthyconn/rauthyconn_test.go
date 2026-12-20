package rauthyconn_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/fluencelabs/rauthy-go"

	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/rauthyconn"
)

// The backend fingerprint publishes no part of the URL, and neither userinfo
// nor a query or fragment changes which instance it names.
func TestBackendIdentityPublishesNoURL(t *testing.T) {
	t.Parallel()
	const base = "https://auth.example.com/syntheticprefix/auth/v1"
	a := rauthyconn.BackendIdentity("https://operator:syntheticpassword@auth.example.com/syntheticprefix/auth/v1")
	b := rauthyconn.BackendIdentity(base)
	if a != b {
		t.Errorf("userinfo changed the identity: %q != %q", a, b)
	}
	if q := rauthyconn.BackendIdentity(base + "?x=1#frag"); q != b {
		t.Errorf("query and fragment changed the identity: %q != %q", q, b)
	}
	for _, part := range []string{"operator", "syntheticpassword", "auth.example.com", "syntheticprefix"} {
		if strings.Contains(a, part) {
			t.Errorf("identity %q contains %q", a, part)
		}
	}
}

func TestBackendIdentityDistinguishesAPIRootPaths(t *testing.T) {
	t.Parallel()
	for _, paths := range [][2]string{
		{"/a/auth/v1", "/b/auth/v1"},
		{"/auth/v1", "/nested/auth/v1"},
		{"/a%2Fb/auth/v1", "/a/b/auth/v1"},
	} {
		t.Run(paths[0]+" vs "+paths[1], func(t *testing.T) {
			t.Parallel()
			a := rauthyconn.BackendIdentity("https://auth.example.com" + paths[0])
			b := rauthyconn.BackendIdentity("https://auth.example.com" + paths[1])
			if a == b {
				t.Fatalf("different API root paths share backend identity %q", a)
			}
		})
	}
}

// BackendOf names the instance the client Connect builds would call: the
// configured URL with Rauthy's API root appended. A URL Connect refuses has
// no backend.
func TestBackendOf(t *testing.T) {
	t.Parallel()
	got, err := rauthyconn.BackendOf("https://auth.example.com")
	if err != nil {
		t.Fatal(err)
	}
	want := rauthyconn.BackendIdentity("https://auth.example.com/auth/v1")
	if got != want {
		t.Errorf("BackendOf = %q, want %q", got, want)
	}
	for _, url := range []string{"", "ftp://auth.example.com", "https://auth.example.com?x=1"} {
		if b, berr := rauthyconn.BackendOf(url); berr == nil {
			t.Errorf("BackendOf(%q) = %q, want an error", url, b)
		}
	}
}

// hiddenParts are the addresses and host names the errors below carry, none
// of which a resource may show.
func hiddenParts() []string {
	return []string{"10.0.3.7", "443", "rauthy.internal", "10.96.0.10"}
}

// sent wraps err as rauthy-go reports a request that failed on the wire.
func sent(err error) error {
	return fmt.Errorf("PUT /password_policy: %w", &url.Error{Op: "Put", URL: "/password_policy", Err: err})
}

func dialed(err error) error {
	return sent(
		&net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(10, 0, 3, 7), Port: 443}, Err: err},
	)
}

// TestShownErrorClassifies: a failure other than an answer from Rauthy is
// shown as ErrRequestFailed with its class, and none of its text.
func TestShownErrorClassifies(t *testing.T) {
	t.Parallel()
	var syntax any
	syntaxErr := json.Unmarshal([]byte("<html>Bad Gateway at 10.0.3.7</html>"), &syntax)
	var typed struct {
		N int `json:"n"`
	}
	typeErr := json.Unmarshal([]byte(`{"n":"rauthy.internal"}`), &typed)
	cert := &x509.Certificate{DNSNames: []string{"rauthy.internal"}}
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"canceled":           {err: sent(context.Canceled), want: "Canceled"},
		"deadline":           {err: sent(context.DeadlineExceeded), want: "Timeout"},
		"net timeout":        {err: dialed(os.ErrDeadlineExceeded), want: "Timeout"},
		"lookup":             {err: dialed(&net.DNSError{Err: "no such host", Name: "rauthy.internal", Server: "10.96.0.10:53", IsNotFound: true}), want: "DNSFailure"},
		"connection refused": {err: dialed(os.NewSyscallError("connect", syscall.ECONNREFUSED)), want: "ConnectionRefused"},
		"connection reset":   {err: dialed(os.NewSyscallError("read", syscall.ECONNRESET)), want: "ConnectionReset"},
		"wrong host":         {err: sent(&tls.CertificateVerificationError{Err: x509.HostnameError{Certificate: cert, Host: "10.0.3.7"}}), want: "TLSFailure"},
		"unknown authority":  {err: sent(x509.UnknownAuthorityError{Cert: cert}), want: "TLSFailure"},
		"not TLS":            {err: sent(tls.RecordHeaderError{Msg: "first record does not look like a TLS handshake"}), want: "TLSFailure"},
		"TLS alert":          {err: sent(tls.AlertError(40)), want: "TLSFailure"},
		"not JSON":           {err: fmt.Errorf("decode PUT /password_policy response: %w", syntaxErr), want: "UndecodableResponse"},
		"wrong JSON":         {err: fmt.Errorf("decode PUT /password_policy response: %w", typeErr), want: "UndecodableResponse"},
		"unknown":            {err: sent(errors.New("broken pipe to 10.0.3.7:443")), want: "Unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := rauthyconn.ShownError(tc.err)
			if !errors.Is(got, rauthyconn.ErrRequestFailed) {
				t.Fatalf("ShownError(%q) = %q, want ErrRequestFailed", tc.err, got)
			}
			if !strings.Contains(got.Error(), "reason "+tc.want+";") {
				t.Errorf("ShownError(%q) = %q, want reason %s", tc.err, got, tc.want)
			}
			for _, part := range hiddenParts() {
				if strings.Contains(got.Error(), part) {
					t.Errorf("ShownError(%q) = %q names %q", tc.err, got, part)
				}
			}
		})
	}
}

// TestShownErrorKeepsRauthysAnswer: an answer in Rauthy's envelope, or with
// no message, names no host and is returned as it is, a 4xx still a client
// error.
func TestShownErrorKeepsRauthysAnswer(t *testing.T) {
	t.Parallel()
	if got := rauthyconn.ShownError(nil); got != nil {
		t.Errorf("ShownError(nil) = %v, want nil", got)
	}
	for _, answer := range []*rauthy.APIError{
		{StatusCode: http.StatusBadRequest, ErrorCode: "BadRequest", Message: "Invalid input: length_min"},
		{StatusCode: http.StatusTooManyRequests, ErrorCode: "TooManyRequests", Message: "slow down"},
		{StatusCode: http.StatusBadGateway, ErrorCode: "Connection", Message: "database unavailable"},
		{StatusCode: http.StatusForbidden, ErrorCode: "Forbidden"},
		{StatusCode: http.StatusNotFound},
	} {
		answer.Method, answer.Path = http.MethodPut, "/password_policy"
		err := fmt.Errorf("wrapped: %w", answer)
		got := rauthyconn.ShownError(err)
		if got != err { //nolint:errorlint // The very error must come back.
			t.Errorf("ShownError(%q) = %q, want it unchanged", err, got)
		}
		if want := answer.StatusCode < http.StatusInternalServerError; rauthyconn.IsClientError(got) != want {
			t.Errorf("IsClientError(ShownError(%q)) = %t, want %t", err, !want, want)
		}
	}
}

// TestShownErrorHidesForeignAnswers: an answer not in Rauthy's envelope, such
// as a proxy's error page, and a refused redirect keep their method, path and
// status, so a 4xx is still a client error, but not their message, which may
// name a host.
func TestShownErrorHidesForeignAnswers(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]*rauthy.APIError{
		"proxy 502": {StatusCode: http.StatusBadGateway, Message: "502 Bad Gateway: upstream 10.0.3.7:443 refused"},
		"proxy 404": {StatusCode: http.StatusNotFound, Message: "no route to rauthy.internal"},
		"redirect": {
			StatusCode: http.StatusTemporaryRedirect,
			Message:    "redirect refused: the server pointed to https://rauthy.internal:443",
		},
		"redirect with an envelope": {
			StatusCode: http.StatusPermanentRedirect, ErrorCode: "Moved",
			Message: "redirect refused: the server pointed to https://rauthy.internal:443",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			answer.Method, answer.Path = http.MethodPut, "/password_policy"
			err := fmt.Errorf("wrapped: %w", answer)
			got := rauthyconn.ShownError(err)
			apiErr, ok := errors.AsType[*rauthy.APIError](got)
			if !ok || apiErr.StatusCode != answer.StatusCode || apiErr.Method != answer.Method ||
				apiErr.Path != answer.Path {
				t.Fatalf("ShownError(%q) = %q, want its method, path and status kept", err, got)
			}
			if want := answer.StatusCode >= http.StatusBadRequest &&
				answer.StatusCode < http.StatusInternalServerError; rauthyconn.IsClientError(got) != want {
				t.Errorf("IsClientError(ShownError(%q)) = %t, want %t", err, !want, want)
			}
			for _, part := range hiddenParts() {
				if strings.Contains(got.Error(), part) {
					t.Errorf("ShownError(%q) = %q names %q", err, got, part)
				}
			}
		})
	}
}
