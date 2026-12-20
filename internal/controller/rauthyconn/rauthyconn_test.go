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
	"net/http/httptest"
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

// TestShownErrorKeepsRauthysAnswer: an answer under one of Rauthy's own
// error codes, or with neither code nor message, names no host and is
// returned as it is, a 4xx still a client error.
func TestShownErrorKeepsRauthysAnswer(t *testing.T) {
	t.Parallel()
	if got := rauthyconn.ShownError(nil); got != nil {
		t.Errorf("ShownError(nil) = %v, want nil", got)
	}
	for _, answer := range []*rauthy.APIError{
		{StatusCode: http.StatusBadRequest, ErrorCode: "BadRequest", Message: "Invalid input: length_min"},
		{StatusCode: http.StatusTooManyRequests},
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

// TestShownErrorHidesForeignAnswers: an answer without one of Rauthy's own
// error codes, such as a proxy's error page, and a refused redirect keep their method, path and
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

// TestShownErrorOnHandshakes: a TLS handshake that fails on the wire, the
// server refusing a client without a certificate or the client distrusting
// the server's certificate, is shown as a TLS failure naming no address.
func TestShownErrorOnHandshakes(t *testing.T) {
	t.Parallel()
	for name, trusted := range map[string]bool{
		"server demands a client certificate": true,
		"server certificate untrusted":        false,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			addr, err := handshakeFailed(t, trusted)
			got := rauthyconn.ShownError(err)
			if !errors.Is(got, rauthyconn.ErrRequestFailed) || !strings.Contains(got.Error(), "reason TLSFailure;") {
				t.Errorf("ShownError(%q) = %q, want reason TLSFailure", err, got)
			}
			host, port, _ := net.SplitHostPort(addr)
			for _, part := range []string{host, port} {
				if strings.Contains(got.Error(), part) {
					t.Errorf("ShownError(%q) = %q names %q", err, got, part)
				}
			}
		})
	}
}

// handshakeFailed returns the address of a TLS server that demands a client
// certificate and the error rauthy-go returns for a PUT to it. A trusting
// client, the test server's own, completes the handshake without a
// certificate and gets the server's alert; any other client distrusts the
// server's certificate.
func handshakeFailed(t *testing.T, trusting bool) (string, error) {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	c, err := rauthyconn.NewClient(srv.URL, "test$key")
	if trusting {
		c, err = rauthy.New(srv.URL, "test$key", rauthy.WithRetryPolicy(1, 0, 0), rauthy.WithHTTPClient(srv.Client()))
	}
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.UpdatePasswordPolicy(t.Context(), rauthy.PasswordPolicy{LengthMin: 8, LengthMax: 128})
	if err == nil {
		t.Fatal("PUT over a failing handshake succeeded")
	}
	opErr, alerted := errors.AsType[*net.OpError](err)
	_, distrusted := errors.AsType[*tls.CertificateVerificationError](err)
	if trusting && (!alerted || opErr.Op != "remote error") || !trusting && !distrusted {
		t.Fatalf("PUT failed with %q (%T), not the handshake failure under test", err, errors.Unwrap(err))
	}
	return srv.Listener.Addr().String(), err
}

// answered is the error rauthy-go returns for a PUT answered with status and
// body.
func answered(t *testing.T, status int, body string) error {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := rauthyconn.NewClient(srv.URL, "test$key")
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.UpdatePasswordPolicy(t.Context(), rauthy.PasswordPolicy{LengthMin: 8, LengthMax: 128})
	if err == nil {
		t.Fatalf("PUT answered %d %s succeeded", status, body)
	}
	return err
}

// TestShownErrorOnAnswers: an answer as rauthy-go parses it off the wire
// keeps its message only under one of Rauthy's own error codes. A gateway's
// JSON error, whose error key rauthy-go also takes as the code, and Rauthy's
// own plain-text 400 keep only their method, path and status.
func TestShownErrorOnAnswers(t *testing.T) {
	t.Parallel()
	const replaced = "the answer carried no Rauthy error code; the provider log has its body"
	for name, tc := range map[string]struct {
		status int
		body   string
		// kept is whether the very error comes back.
		kept bool
	}{
		"gateway JSON with a message": {
			status: http.StatusBadGateway,
			body:   `{"error":"Bad Gateway","message":"Connection refused: rauthy-svc.auth.svc/10.1.2.3:8080"}`,
		},
		"gateway JSON with only an error": {
			status: http.StatusBadGateway, body: `{"error":"rauthy-svc:8080 unreachable"}`,
		},
		"Actix plain text": {
			status: http.StatusBadRequest, body: "Json deserialize error: unknown field `rauthy-svc:8080`",
		},
		"Rauthy envelope": {
			status: http.StatusBadRequest, kept: true,
			body: `{"timestamp":1700000000,"error":"BadRequest","message":"Invalid input: length_min"}`,
		},
		"Rauthy error carrying data": {
			status: http.StatusTooManyRequests, kept: true,
			body: `{"timestamp":1700000000,"error":{"TooManyRequests":1700000060},"message":"slow down"}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := answered(t, tc.status, tc.body)
			got := rauthyconn.ShownError(err)
			if tc.kept {
				if got != err { //nolint:errorlint // The very error must come back.
					t.Errorf("ShownError(%q) = %q, want it unchanged", err, got)
				}
				return
			}
			apiErr, ok := errors.AsType[*rauthy.APIError](got)
			if !ok || apiErr.Method != http.MethodPut || apiErr.Path != "/password_policy" ||
				apiErr.StatusCode != tc.status || apiErr.ErrorCode != "" || apiErr.Message != replaced {
				t.Errorf("ShownError(%q) = %q, want only its method, path and status", err, got)
			}
			for _, part := range []string{"rauthy-svc", "10.1.2.3", "8080"} {
				if strings.Contains(got.Error(), part) {
					t.Errorf("ShownError(%q) = %q names %q", err, got, part)
				}
			}
		})
	}
}
