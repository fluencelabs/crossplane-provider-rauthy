// Package rauthyconn connects a managed resource to the Rauthy instance its
// ClusterProviderConfig names.
package rauthyconn

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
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

// ErrNoProviderConfig is returned for a resource without a providerConfigRef.
var ErrNoProviderConfig = errors.New("no providerConfigRef set")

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
	ref := mg.GetProviderConfigReference()
	if ref == nil {
		return nil, ErrNoProviderConfig
	}
	if ref.Kind != v1alpha1.ClusterProviderConfigKind {
		return nil, fmt.Errorf(
			"unsupported provider config kind %q: only %s is supported",
			ref.Kind, v1alpha1.ClusterProviderConfigKind,
		)
	}

	if err := usage.Track(ctx, mg); err != nil {
		return nil, fmt.Errorf("cannot track ClusterProviderConfig usage: %w", err)
	}

	pc := &v1alpha1.ClusterProviderConfig{}
	if err := c.Get(ctx, types.NamespacedName{Name: ref.Name}, pc); err != nil {
		return nil, fmt.Errorf("cannot get ClusterProviderConfig %q: %w", ref.Name, err)
	}

	raw, err := readAPIKey(ctx, secrets, pc.Spec.Credentials)
	if err != nil {
		return nil, fmt.Errorf("cannot read the Rauthy API key: %w", err)
	}
	key := strings.TrimSpace(string(raw))

	api, err := newClient(pc.Spec.URL, key)
	if err != nil {
		return nil, fmt.Errorf("cannot build the Rauthy client: %w", err)
	}
	backend, err := backendOf(api)
	if err != nil {
		return nil, err
	}
	return &Connection{API: api, Config: pc, Key: rauthy.NewSecret(key), Backend: backend}, nil
}

// BackendOf is the Backend that Connect derives for a ClusterProviderConfig
// with this url. It sends nothing and needs no API key.
func BackendOf(url string) (string, error) {
	api, err := newClient(url, "unused")
	if err != nil {
		return "", fmt.Errorf("cannot build the Rauthy client: %w", err)
	}
	return backendOf(api)
}

func backendOf(api *rauthy.Client) (string, error) {
	return BackendIdentity(api.BaseURL().Reveal())
}

// BackendIdentity names the Rauthy instance in an ownership record by a hash
// of its scheme, host and API root path. Userinfo, query and fragment are
// dropped, and the path is hashed, so nothing of the ProviderConfig URL
// reaches a resource's status, which tenants can read.
func BackendIdentity(base string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("cannot parse the Rauthy URL: %w", err)
	}
	id := (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath}).String()
	sum := sha256.Sum256([]byte("rauthy-backend-v1\x00" + id))
	return "sha256:" + hex.EncodeToString(sum[:]), nil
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
