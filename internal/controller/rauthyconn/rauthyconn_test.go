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
		"bare wrong host":    {err: sent(x509.HostnameError{Certificate: cert, Host: "10.0.3.7"}), want: "TLSFailure"},
		"verification":       {err: sent(&tls.CertificateVerificationError{Err: errors.New("verification failed")}), want: "TLSFailure"},
		"unknown authority":  {err: sent(x509.UnknownAuthorityError{Cert: cert}), want: "TLSFailure"},
		"not TLS":            {err: sent(tls.RecordHeaderError{Msg: "first record does not look like a TLS handshake"}), want: "TLSFailure"},
		"expired":            {err: sent(x509.CertificateInvalidError{Cert: cert, Reason: x509.Expired}), want: "TLSFailure"},
		"TLS alert":          {err: sent(tls.AlertError(42)), want: "TLSFailure"},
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

// TestShownErrorKeepsRauthysCode: an answer under one of Rauthy's own
// error codes keeps its code, method, path, status and client-error class,
// but not its message; one with neither code nor message names no host and is
// returned as it is, a 4xx still a client error.
func TestShownErrorKeepsRauthysCode(t *testing.T) {
	t.Parallel()
	if got := rauthyconn.ShownError(nil); got != nil {
		t.Errorf("ShownError(nil) = %v, want nil", got)
	}
	for _, answer := range []*rauthy.APIError{
		{StatusCode: http.StatusBadRequest, ErrorCode: "BadRequest", Message: "Invalid input: length_min"},
		{StatusCode: http.StatusBadGateway, ErrorCode: "Connection", Message: "database unavailable"},
		{StatusCode: http.StatusForbidden, ErrorCode: "Forbidden"},
	} {
		answer.Method, answer.Path = http.MethodPut, "/password_policy"
		err := fmt.Errorf("wrapped: %w", answer)
		checkCodeOnly(t, err, rauthyconn.ShownError(err), answer.ErrorCode)
	}
	for _, answer := range []*rauthy.APIError{{StatusCode: http.StatusTooManyRequests}, {StatusCode: http.StatusNotFound}} {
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
			StatusCode: http.StatusPermanentRedirect, ErrorCode: "NotFound",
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
			if answer.StatusCode < http.StatusBadRequest {
				checkRedirectShown(t, err, got)
			}
		})
	}
}

// checkRedirectShown checks that got, shown for the refused redirect err, says
// the redirect was refused and names no Rauthy code, even if err carries one.
func checkRedirectShown(t *testing.T, err, got error) {
	t.Helper()
	if !strings.Contains(got.Error(), "redirect refused") || strings.Contains(got.Error(), "Rauthy code") {
		t.Errorf("ShownError(%q) = %q, want a refused redirect, not a Rauthy code", err, got)
	}
}

// TestShownErrorKeepsEveryRauthyCode: each of Rauthy's string error codes is
// kept as the code without the message; a near miss, such as another case, a
// Rust variant name serialised under another name or a code Rauthy does not
// have, is not kept.
func TestShownErrorKeepsEveryRauthyCode(t *testing.T) {
	t.Parallel()
	// The ErrorResponseType variants of Rauthy v0.37.2 (src/error/src/lib.rs)
	// that serialise as a plain string, written out rather than taken from the
	// code under test.
	codes := []string{
		"BadRequest", "Blocked", "Connection", "CSRFTokenError", "Database", "DatabaseIo", "Disabled",
		"Encryption", "Forbidden", "Internal", "invalid_grant", "invalid_client_metadata", "invalid_target",
		"JwtToken", "JoseError", "MfaRequired", "NoSession", "NotFound", "PasswordExpired", "PasswordRefresh",
		"PreconditionRequired", "Scim", "SessionExpired", "SessionTimeout", "Timeout", "Unauthorized",
		"NotAccepted",
	}
	if len(codes) != 27 {
		t.Fatalf("%d codes listed, want Rauthy v0.37.2's 27", len(codes))
	}
	const message = "upstream 10.0.0.5:8080 refused"
	for _, code := range codes {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			err := error(&rauthy.APIError{
				Method: http.MethodPut, Path: "/password_policy",
				StatusCode: http.StatusBadRequest, ErrorCode: code, Message: message,
			})
			checkCodeOnly(t, err, rauthyconn.ShownError(err), code)
		})
	}
	for _, code := range []string{"notfound", "InvalidGrant", "Moved"} {
		t.Run("near miss "+code, func(t *testing.T) {
			t.Parallel()
			err := error(&rauthy.APIError{
				Method: http.MethodPut, Path: "/password_policy",
				StatusCode: http.StatusBadRequest, ErrorCode: code, Message: message,
			})
			got := rauthyconn.ShownError(err)
			apiErr, ok := errors.AsType[*rauthy.APIError](got)
			if !ok || apiErr.ErrorCode != "" || strings.Contains(got.Error(), code) ||
				strings.Contains(got.Error(), message) {
				t.Errorf("ShownError(%q) = %q, want neither the code nor the message", err, got)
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

// TestShownErrorDropsMessagesUnderRauthyCodes: rauthy-go takes the code and
// the message from the error and message keys of any JSON body, so a gateway
// in front of Rauthy may answer under one of Rauthy's own codes with a message
// naming hosts. Under a Rauthy code the shown error keeps the code, method,
// path and status, so a 4xx is still a client error, but never the message.
func TestShownErrorDropsMessagesUnderRauthyCodes(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		status     int
		body, code string
	}{
		"ext-authz 401": {
			status: http.StatusUnauthorized, code: "Unauthorized",
			body: `{"error":"Unauthorized","message":"ext-authz at authz.internal.svc:9001 (10.0.4.7) rejected the request"}`,
		},
		"gateway 504": {
			status: http.StatusGatewayTimeout, code: "Timeout",
			body: `{"error":"Timeout","message":"upstream 10.0.0.5:8080 timed out"}`,
		},
		"Spring-style 403": {
			status: http.StatusForbidden, code: "Forbidden",
			body: `{"timestamp":"2026-12-20T10:00:00.000+00:00","status":403,"error":"Forbidden",` +
				`"message":"denied by rauthy-svc.auth.svc/10.1.2.3:8080","path":"/auth/v1/password_policy"}`,
		},
		"Rauthy envelope": {
			status: http.StatusBadRequest, code: "BadRequest",
			body: `{"timestamp":1700000000,"error":"BadRequest","message":"Invalid input: length_min"}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := answered(t, tc.status, tc.body)
			checkCodeOnly(t, err, rauthyconn.ShownError(err), tc.code)
			for _, part := range []string{"authz.internal", "9001", "10.0.4.7", "10.0.0.5", "8080", "rauthy-svc", "10.1.2.3"} {
				if got := rauthyconn.ShownError(err); strings.Contains(got.Error(), part) {
					t.Errorf("ShownError(%q) = %q names %q", err, got, part)
				}
			}
		})
	}
}

// checkCodeOnly checks that got, shown for the answer err, keeps its code,
// method, path, status and client-error class, but not its message, and
// points to the provider log only when there was a message.
func checkCodeOnly(t *testing.T, err, got error, code string) {
	t.Helper()
	answer, _ := errors.AsType[*rauthy.APIError](err)
	apiErr, ok := errors.AsType[*rauthy.APIError](got)
	if !ok || apiErr.Method != answer.Method || apiErr.Path != answer.Path ||
		apiErr.StatusCode != answer.StatusCode || apiErr.ErrorCode != code {
		t.Fatalf("ShownError(%q) = %q, want its code %s, method, path and status kept", err, got, code)
	}
	want := fmt.Sprintf("%s %s: HTTP %d: ", answer.Method, answer.Path, answer.StatusCode)
	if !strings.HasPrefix(got.Error(), want) || !strings.Contains(got.Error(), code) {
		t.Errorf("ShownError(%q) = %q, want it to start with %q and name %s", err, got, want, code)
	}
	if answer.Message != "" && strings.Contains(got.Error(), answer.Message) {
		t.Errorf("ShownError(%q) = %q keeps the message %q", err, got, answer.Message)
	}
	if hasMessage := answer.Message != ""; strings.Contains(got.Error(), "provider log") != hasMessage {
		t.Errorf("ShownError(%q) = %q, want the provider log named: %t", err, got, hasMessage)
	}
	if client := rauthyconn.IsClientError(err); rauthyconn.IsClientError(got) != client {
		t.Errorf("IsClientError(ShownError(%q)) = %t, want %t", err, !client, client)
	}
}

// TestShownErrorOnUnparseableRedirect: a redirect whose Location does not
// parse fails before there is an answer to show, so it is shown as reason
// Unknown, naming nothing of the Location or the server.
func TestShownErrorOnUnparseableRedirect(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "http://[rauthy.internal")
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	c, err := rauthyconn.NewClient(srv.URL, "test$key")
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.UpdatePasswordPolicy(t.Context(), rauthy.PasswordPolicy{LengthMin: 8, LengthMax: 128})
	if _, isAnswer := errors.AsType[*rauthy.APIError](err); err == nil || isAnswer {
		t.Fatalf("PUT redirected to an unparseable Location = %v, want a failure without an answer", err)
	}
	got := rauthyconn.ShownError(err)
	if !errors.Is(got, rauthyconn.ErrRequestFailed) || !strings.Contains(got.Error(), "reason Unknown;") {
		t.Errorf("ShownError(%q) = %q, want reason Unknown", err, got)
	}
	host, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	for _, part := range []string{"rauthy.internal", host, port} {
		if strings.Contains(got.Error(), part) {
			t.Errorf("ShownError(%q) = %q names %q", err, got, part)
		}
	}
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
// without one of Rauthy's own error codes, a gateway's JSON error, whose
// error key rauthy-go takes as the code, or Rauthy's own plain-text 400, keeps
// only its method, path and status, and points to the provider log for what
// rauthy-go makes of it there: the message, or the code when there is no
// message. One of Rauthy's errors carrying data, which rauthy-go reads as
// neither code nor message, comes back as it is.
func TestShownErrorOnAnswers(t *testing.T) {
	t.Parallel()
	const (
		noCode      = "the answer carried no Rauthy error code; the provider log has its "
		withMessage = noCode + "message"
		withCode    = noCode + "code"
	)
	for name, tc := range map[string]struct {
		status int
		body   string
		// kept is whether the very error comes back.
		kept bool
		// replaced is the message shown in place of the answer's own.
		replaced string
	}{
		"gateway JSON with a message": {
			status:   http.StatusBadGateway,
			body:     `{"error":"Bad Gateway","message":"Connection refused: rauthy-svc.auth.svc/10.1.2.3:8080"}`,
			replaced: withMessage,
		},
		"gateway JSON with only an error": {
			status: http.StatusBadGateway, body: `{"error":"rauthy-svc:8080 unreachable"}`, replaced: withCode,
		},
		"Actix plain text": {
			status: http.StatusBadRequest, body: "Json deserialize error: unknown field `rauthy-svc:8080`",
			replaced: withMessage,
		},
		"foreign code with a message": {
			status: http.StatusTeapot, body: `{"error":"Teapot","message":"brewed at 10.1.2.3:8080"}`,
			replaced: withMessage,
		},
		"foreign code without a message": {
			status: http.StatusTeapot, body: `{"error":"Teapot"}`, replaced: withCode,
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
				apiErr.StatusCode != tc.status || apiErr.ErrorCode != "" || apiErr.Message != tc.replaced {
				t.Errorf("ShownError(%q) = %q, want only its method, path and status, and %q",
					err, got, tc.replaced)
			}
			for _, part := range []string{"rauthy-svc", "10.1.2.3", "8080"} {
				if strings.Contains(got.Error(), part) {
					t.Errorf("ShownError(%q) = %q names %q", err, got, part)
				}
			}
		})
	}
}
