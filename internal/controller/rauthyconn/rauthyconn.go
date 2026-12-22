// Package rauthyconn connects a managed resource to the Rauthy instance its
// ClusterProviderConfig names.
package rauthyconn

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	xpv2 "github.com/crossplane/crossplane/apis/v2/core/v2"
	"github.com/fluencelabs/rauthy-go"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	kube "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
)

// HTTPTimeout bounds every request made through a connection's Rauthy client.
const HTTPTimeout = 30 * time.Second

var (
	// ErrNoProviderConfig is returned for a resource without a
	// providerConfigRef.
	ErrNoProviderConfig = errors.New("no providerConfigRef set")
	// ErrUnsupportedKind is returned for a providerConfigRef to a kind other
	// than ClusterProviderConfig.
	ErrUnsupportedKind = errors.New("unsupported provider config kind")
	// ErrUnusableURL is returned for a ClusterProviderConfig url no Rauthy
	// client can be built for.
	ErrUnusableURL = errors.New("cannot build the Rauthy client")

	// ErrRequestFailed is ShownError's error for a request to Rauthy that
	// failed before or while Rauthy answered.
	ErrRequestFailed = errors.New("the request to Rauthy failed")

	errNoAPIKey = errors.New("the selected key of the credentials Secret is missing or blank")
)

// UsageTracker records that a managed resource uses its provider config.
type UsageTracker interface {
	Track(ctx context.Context, mg resource.ModernManaged) error
}

// Connection is a managed resource's resolved connection to Rauthy.
type Connection struct {
	// API is the Rauthy client. It makes one attempt per request, so that a
	// reconcile retry decides again before every write, and follows no
	// redirects.
	API *rauthy.Client
	// Config is the ClusterProviderConfig the resource references.
	Config *v1alpha1.ClusterProviderConfig
	// Key is the API key API authenticates with.
	Key rauthy.Secret
	// Backend is the BackendIdentity of API's base URL.
	Backend string
}

// Connect tracks mg's use of its ClusterProviderConfig, reads that config
// through c and its API key through secrets, and builds a client for that
// Rauthy instance. secrets must not be the cached client: a cached read would
// start an informer over every Secret in the cluster.
func Connect(
	ctx context.Context,
	c, secrets kube.Reader,
	usage UsageTracker,
	mg resource.ModernManaged,
) (*Connection, error) {
	name, err := configName(mg)
	if err != nil {
		return nil, err
	}

	if err = usage.Track(ctx, mg); err != nil {
		return nil, fmt.Errorf("cannot track ClusterProviderConfig usage: %w", err)
	}

	pc, err := getConfig(ctx, c, name)
	if err != nil {
		return nil, err
	}

	raw, err := readAPIKey(ctx, secrets, pc.Spec.Credentials)
	if err != nil {
		return nil, fmt.Errorf("cannot read the Rauthy API key: %w", err)
	}
	key := strings.TrimSpace(string(raw))
	if key == "" {
		return nil, fmt.Errorf("cannot read the Rauthy API key: %w", errNoAPIKey)
	}

	api, backend, err := clientFor(pc.Spec.URL, key)
	if err != nil {
		return nil, err
	}
	return &Connection{API: api, Config: pc, Key: rauthy.NewSecret(key), Backend: backend}, nil
}

// BackendFor is the Backend that Connect derives for mg, with its
// ClusterProviderConfig read now through c. It sends nothing to Rauthy and
// reads no API key. A reference that cannot be followed is ErrNoProviderConfig
// or ErrUnsupportedKind, a missing config a NotFound API error, and a url no
// client can be built for ErrUnusableURL; Connect fails on each of them too.
func BackendFor(ctx context.Context, c kube.Reader, mg resource.ModernManaged) (string, error) {
	name, err := configName(mg)
	if err != nil {
		return "", err
	}
	pc, err := getConfig(ctx, c, name)
	if err != nil {
		return "", err
	}
	return BackendOf(pc.Spec.URL)
}

// BackendOf is the Backend that Connect derives for a ClusterProviderConfig
// with this url, or ErrUnusableURL. It sends nothing and needs no API key.
func BackendOf(url string) (string, error) {
	_, b, err := clientFor(url, "unused")
	return b, err
}

// clientFor builds the Rauthy client for url and key and derives its
// Backend; a client that cannot be built is ErrUnusableURL. key must not be
// blank, so that only the url can be what the client refuses.
func clientFor(url, key string) (*rauthy.Client, string, error) {
	api, err := newClient(url, key)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %w", ErrUnusableURL, err)
	}
	return api, BackendIdentity(api.BaseURL().Reveal()), nil
}

// configName is the name of the ClusterProviderConfig mg references.
func configName(mg resource.ModernManaged) (string, error) {
	ref := mg.GetProviderConfigReference()
	if ref == nil {
		return "", ErrNoProviderConfig
	}
	if ref.Kind != v1alpha1.ClusterProviderConfigKind {
		return "", fmt.Errorf("%w %q: only %s is supported",
			ErrUnsupportedKind, ref.Kind, v1alpha1.ClusterProviderConfigKind)
	}
	return ref.Name, nil
}

// getConfig reads the ClusterProviderConfig name through c. The error wraps
// the API error, so kerrors.IsNotFound tells a missing config.
func getConfig(ctx context.Context, c kube.Reader, name string) (*v1alpha1.ClusterProviderConfig, error) {
	pc := &v1alpha1.ClusterProviderConfig{}
	if err := c.Get(ctx, types.NamespacedName{Name: name}, pc); err != nil {
		return nil, fmt.Errorf("cannot get ClusterProviderConfig %q: %w", name, err)
	}
	return pc, nil
}

// BackendIdentity names the Rauthy instance in an ownership record by a hash
// of its scheme, host and API root path. Userinfo, query and fragment are
// dropped, and the path is hashed, so nothing of the ProviderConfig URL
// reaches a resource's status, which tenants can read. base is a client's
// base URL, which rauthy.New has already parsed and normalised, so it parses;
// were it not to, the whole of base is hashed instead.
func BackendIdentity(base string) string {
	id := base
	if u, err := url.Parse(base); err == nil {
		id = (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath}).String()
	}
	sum := sha256.Sum256([]byte("rauthy-backend-v1\x00" + id))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// IsClientError reports whether err is a 4xx answer from Rauthy: Rauthy
// understood the request and refused it.
func IsClientError(err error) bool {
	apiErr, ok := errors.AsType[*rauthy.APIError](err)
	return ok && apiErr.StatusCode >= http.StatusBadRequest && apiErr.StatusCode < http.StatusInternalServerError
}

// isRauthyErrorCode reports whether code is one of Rauthy v0.37.2's
// ErrorResponseType codes that serialise as a string (src/error/src/lib.rs).
// The ones that carry data, such as TooManyRequests, serialise as an object,
// which rauthy-go reads as no code and no message.
func isRauthyErrorCode(code string) bool {
	switch code {
	case "BadRequest", "Blocked", "Connection", "CSRFTokenError", "Database", "DatabaseIo", "Disabled",
		"Encryption", "Forbidden", "Internal", "invalid_grant", "invalid_client_metadata", "invalid_target",
		"JwtToken", "JoseError", "MfaRequired", "NoSession", "NotFound", "PasswordExpired", "PasswordRefresh",
		"PreconditionRequired", "Scim", "SessionExpired", "SessionTimeout", "Timeout", "Unauthorized",
		"NotAccepted":
		return true
	}
	return false
}

// ShownError is err as a resource may show it. An answer keeps its method,
// path and status, so a 4xx is still a client error, but never a message:
// rauthy-go takes the code and the message from the error and message keys of
// any JSON body, so a gateway in front of Rauthy can send the same shape as
// Rauthy's errors with a message naming hosts. An answer under one of
// Rauthy's own error codes keeps the code, and points to the provider log only
// when it carried a message; one with neither code nor message is returned as
// it is; any other keeps neither, since a body not from Rauthy may name hosts
// in its code too. A redirect refused with a response keeps
// only its method, path and status, since it names where it pointed, which a
// relative Location takes from the config's url. Any other failure, made
// before Rauthy answered or while reading the answer, names the address
// dialled, the host looked up or the certificate's names, so it becomes
// ErrRequestFailed with a class of failure that names no host: Timeout,
// Canceled, DNSFailure, ConnectionRefused, ConnectionReset, TLSFailure,
// UndecodableResponse or Unknown. A redirect whose Location does not parse
// fails before there is a response, so it is shown as reason Unknown. The
// provider log has the cause, or the message of an answer, or its code when
// it carried no message. The result is for
// display and status only: it drops rauthy-go's not-found flag, so it must not
// be classified with rauthy.IsNotFound; classify the original err.
func ShownError(err error) error {
	apiErr, ok := errors.AsType[*rauthy.APIError](err)
	switch {
	case err == nil:
		return nil
	case ok && apiErr.StatusCode >= http.StatusMultipleChoices && apiErr.StatusCode < http.StatusBadRequest:
		return answerWithout(apiErr, "", "redirect refused; the provider log has where it pointed")
	case ok && isRauthyErrorCode(apiErr.ErrorCode):
		message := "Rauthy code " + apiErr.ErrorCode
		if apiErr.Message != "" {
			message += "; the provider log has its message"
		}
		return answerWithout(apiErr, apiErr.ErrorCode, message)
	case ok && apiErr.ErrorCode == "" && apiErr.Message == "":
		return err
	case ok && apiErr.Message != "":
		return answerWithout(apiErr, "", "the answer carried no Rauthy error code; the provider log has its message")
	case ok:
		return answerWithout(apiErr, "", "the answer carried no Rauthy error code; the provider log has its code")
	}
	return fmt.Errorf("%w with reason %s; the provider log has the cause", ErrRequestFailed, failureClass(err))
}

// answerWithout is apiErr with code and message in place of its own.
func answerWithout(apiErr *rauthy.APIError, code, message string) error {
	return &rauthy.APIError{
		Method: apiErr.Method, Path: apiErr.Path, StatusCode: apiErr.StatusCode, ErrorCode: code, Message: message,
	}
}

// failureClass names the class of a failure that is not an answer from
// Rauthy, from the types in err's chain, never from its text.
func failureClass(err error) string {
	netErr, isNet := errors.AsType[net.Error](err)
	switch {
	case errors.Is(err, context.Canceled):
		return "Canceled"
	case errors.Is(err, context.DeadlineExceeded), isNet && netErr.Timeout():
		return "Timeout"
	case isType[*net.DNSError](err):
		return "DNSFailure"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "ConnectionRefused"
	case errors.Is(err, syscall.ECONNRESET):
		return "ConnectionReset"
	case isTLSFailure(err):
		return "TLSFailure"
	case isType[*json.SyntaxError](err), isType[*json.UnmarshalTypeError](err):
		return "UndecodableResponse"
	}
	return "Unknown"
}

// isTLSFailure reports a TLS failure: a certificate the client rejects, a
// peer that does not speak TLS, or a fatal TLS alert the server sent, which
// crypto/tls reports over TCP as a *net.OpError with Op "remote error".
func isTLSFailure(err error) bool {
	if opErr, ok := errors.AsType[*net.OpError](err); ok && opErr.Op == "remote error" {
		return true
	}
	return isType[*tls.CertificateVerificationError](err) || isType[tls.RecordHeaderError](err) ||
		isType[tls.AlertError](err) || isType[x509.HostnameError](err) ||
		isType[x509.UnknownAuthorityError](err) || isType[x509.CertificateInvalidError](err)
}

func isType[T error](err error) bool {
	_, ok := errors.AsType[T](err)
	return ok
}

// readAPIKey reads the API key from its Secret through r.
func readAPIKey(ctx context.Context, r kube.Reader, creds v1alpha1.ProviderCredentials) ([]byte, error) {
	if creds.Source != xpv2.CredentialsSourceSecret {
		return nil, fmt.Errorf("unsupported credentials source %q: only Secret is supported", creds.Source)
	}
	sel := creds.SecretRef
	s := &corev1.Secret{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: sel.Namespace, Name: sel.Name}, s); err != nil {
		return nil, fmt.Errorf("cannot get the credentials Secret: %w", err)
	}
	return s.Data[sel.Key], nil
}

// newClient builds a Rauthy client that makes one attempt per request and
// follows no redirects.
func newClient(baseURL, key string) (*rauthy.Client, error) {
	return rauthy.New(baseURL, key,
		// Reconcile retries must confirm ownership before every write.
		rauthy.WithRetryPolicy(1, 0, 0),
		rauthy.WithHTTPClient(&http.Client{
			Timeout:       HTTPTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}))
}
