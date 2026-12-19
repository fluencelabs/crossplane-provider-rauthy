// Package client reconciles the Client managed resource: an OIDC client in
// Rauthy.
package client

import (
	"context"
	"fmt"
	"sync/atomic"

	"github.com/crossplane/crossplane-runtime/v2/pkg/controller"
	"github.com/crossplane/crossplane-runtime/v2/pkg/logging"
	"github.com/crossplane/crossplane-runtime/v2/pkg/reconciler/managed"
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	"k8s.io/utils/clock"
	ctrl "sigs.k8s.io/controller-runtime"
	kube "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/mrsetup"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/rauthyconn"
)

// rauthyHTTPTimeout is also the request budget used when settling pending creates.
const rauthyHTTPTimeout = rauthyconn.HTTPTimeout

// Allow another request budget for Rauthy's queue after a caller times out.
const creationQueueAllowance = rauthyHTTPTimeout

// SetupGated adds the Client controller once its CRD is present.
func SetupGated(mgr ctrl.Manager, o controller.Options) error {
	o.Gate.Register(func() {
		if err := Setup(mgr, o); err != nil {
			panic(fmt.Errorf("cannot set up the Client controller: %w", err))
		}
	}, v1alpha1.ClientGroupVersionKind)
	return nil
}

// Setup adds a controller that reconciles Client managed resources.
func Setup(mgr ctrl.Manager, o controller.Options) error {
	if err := mgr.GetFieldIndexer().IndexField(context.Background(), &v1alpha1.Client{}, ClientIDIndex,
		IndexClientID); err != nil {
		return fmt.Errorf("cannot index Clients by recorded client id: %w", err)
	}

	k := mrsetup.Kind{
		GroupKind:        v1alpha1.ClientGroupKind,
		GroupVersionKind: v1alpha1.ClientGroupVersionKind,
		Object:           &v1alpha1.Client{},
		List:             &v1alpha1.ClientList{},
	}
	return mrsetup.Setup(mgr, o, k, ReconcilerOptions(&Connector{
		Kube:   mgr.GetClient(),
		Reader: mgr.GetAPIReader(),
		Usage:  resource.NewProviderConfigUsageTracker(mgr.GetClient(), &v1alpha1.ProviderConfigUsage{}),
		Logger: mrsetup.Logger(o, k),
	})...)
}

// ReconcilerOptions are the options every Client reconciler is built with;
// Setup adds logging, events, metrics and feature flags on top.
func ReconcilerOptions(c *Connector) []managed.ReconcilerOption {
	return []managed.ReconcilerOption{
		managed.WithTypedExternalConnector[*v1alpha1.Client](c),
		// The client id is the external name, known before the create. An
		// interrupted create is therefore safe to retry: status.ownership,
		// not the runtime's create annotations, decides what is ours.
		managed.WithDeterministicExternalName(true),
	}
}

// Connector builds an external client from a Client's ClusterProviderConfig.
type Connector struct {
	// Kube is the manager's (cached) client.
	Kube kube.Client
	// Reader reads from the API server without a cache; ownership is
	// confirmed and the API key read through it. Kube is used when it is
	// nil, which is only right for a client that has no cache. When Reader
	// is set, Kube must index Clients by ClientIDIndex.
	Reader kube.Reader
	Usage  rauthyconn.UsageTracker
	// Logger receives what only the provider's operator may see, such as
	// which Client holds a record that blocks another one. Nil discards it.
	Logger logging.Logger
	// Clock supplies creation timestamps and pending request expiry. Nil uses real time.
	Clock clock.PassiveClock

	// crd is shared by every external client of this connector: once the
	// installed CRD is found to prune status.ownership, no further client is
	// created until the provider restarts with current CRDs.
	crd atomic.Bool
}

// Connect resolves the ClusterProviderConfig, reads the API key and returns a
// client for that Rauthy instance.
func (c *Connector) Connect(
	ctx context.Context,
	cr *v1alpha1.Client,
) (managed.TypedExternalClient[*v1alpha1.Client], error) {
	reader, cache := c.Reader, kube.Reader(c.Kube)
	if reader == nil {
		reader, cache = c.Kube, nil
	}
	conn, err := rauthyconn.Connect(ctx, c.Kube, reader, c.Usage, cr)
	if err != nil {
		return nil, err
	}
	e := newExternal(
		conn.API,
		c.Kube.Status(),
		reader,
		cache,
		issuerFor(conn.Config.Spec.URL, conn.Config.Spec.IssuerURL),
		conn.Backend,
		conn.Key,
		&c.crd,
	)
	if c.Clock != nil {
		e.clock = c.Clock
	}
	if c.Logger != nil {
		e.log = c.Logger
	}
	return e, nil
}
