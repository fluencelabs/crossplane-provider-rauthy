// Package passwordpolicy reconciles the PasswordPolicy managed resource: the
// password policy of a Rauthy instance, which the provider can write but not
// read.
package passwordpolicy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/crossplane/crossplane-runtime/v2/pkg/controller"
	"github.com/crossplane/crossplane-runtime/v2/pkg/logging"
	"github.com/crossplane/crossplane-runtime/v2/pkg/meta"
	"github.com/crossplane/crossplane-runtime/v2/pkg/reconciler/managed"
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	"k8s.io/utils/clock"
	ctrl "sigs.k8s.io/controller-runtime"
	kube "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/mrsetup"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/rauthyconn"
)

// DefaultResync is how long a written policy is trusted when Options leave
// Resync unset.
const DefaultResync = time.Hour

// ErrNamespace is returned for a PasswordPolicy outside the one namespace the
// provider allows to hold it.
var ErrNamespace = errors.New("the provider does not allow a PasswordPolicy in this namespace")

// Options configure the PasswordPolicy controller beyond controller.Options.
type Options struct {
	// Resync is how long a written policy is trusted before it is written
	// again with an unchanged spec. Nothing else corrects a change made in
	// Rauthy, which the provider cannot read.
	Resync time.Duration
	// Namespace is the only namespace whose PasswordPolicies are written.
	// The password policy is instance-wide, so it must not be writable from
	// every namespace that may create a PasswordPolicy. Empty refuses all.
	Namespace string
}

// SetupGated adds the PasswordPolicy controller once its CRD is present.
func SetupGated(mgr ctrl.Manager, o controller.Options, po Options) error {
	return mrsetup.SetupGated(mgr, o, Kind(), func(mgr ctrl.Manager, o controller.Options) error {
		return Setup(mgr, o, po)
	})
}

// Kind is how the PasswordPolicy controller is built. It reconciles one
// resource at a time: the singleton guard reads which PasswordPolicies record
// an instance before the PUT and the record is written only after it, so two
// reconciles at once could both pass the guard and both write.
func Kind() mrsetup.Kind {
	return mrsetup.Kind{
		GroupVersionKind:        v1alpha1.PasswordPolicyGroupVersionKind,
		Object:                  &v1alpha1.PasswordPolicy{},
		List:                    &v1alpha1.PasswordPolicyList{},
		MaxConcurrentReconciles: 1,
	}
}

// Setup adds a controller that reconciles PasswordPolicy managed resources.
func Setup(mgr ctrl.Manager, o controller.Options, po Options) error {
	k := Kind()
	return mrsetup.Setup(mgr, o, k,
		managed.WithTypedExternalConnector[*v1alpha1.PasswordPolicy](connectorFor(mgr, po, mrsetup.Logger(o, k))),
	)
}

// clients is the part of a manager a Connector is built from.
type clients interface {
	GetClient() kube.Client
	GetAPIReader() kube.Reader
}

// connectorFor is newConnector; tests replace it to see the Options Setup
// was given.
//
//nolint:gochecknoglobals // A test seam.
var connectorFor = newConnector

// newConnector builds the Connector Setup uses. It reads through the
// manager's uncached reader, so the guard sees a write another reconcile
// recorded a moment ago.
func newConnector(m clients, po Options, log logging.Logger) *Connector {
	return &Connector{
		Kube:      m.GetClient(),
		Reader:    m.GetAPIReader(),
		Usage:     resource.NewProviderConfigUsageTracker(m.GetClient(), &v1alpha1.ProviderConfigUsage{}),
		Namespace: po.Namespace,
		Resync:    po.Resync,
		Logger:    log,
	}
}

// Connector builds an external client from a PasswordPolicy's
// ClusterProviderConfig.
type Connector struct {
	// Kube is the manager's (cached) client.
	Kube kube.Client
	// Reader reads from the API server without a cache: the
	// ClusterProviderConfig, its API key, and the PasswordPolicies and
	// configs the singleton guard compares. Kube is used when it is nil.
	Reader kube.Reader
	Usage  rauthyconn.UsageTracker
	// Namespace is Options.Namespace.
	Namespace string
	// Resync is DefaultResync when zero.
	Resync time.Duration
	// Clock stamps writes and ages them. Nil uses real time.
	Clock clock.PassiveClock
	// Logger receives what only the provider's operator may see, such as
	// which PasswordPolicy blocks another one. Nil discards it.
	Logger logging.Logger
}

// Connect resolves the ClusterProviderConfig, reads the API key and returns a
// client for that Rauthy instance. A resource outside Namespace is refused
// before any of that. A deleted resource gets a client that needs none of
// them, wherever it is: deletion leaves Rauthy alone.
func (c *Connector) Connect(
	ctx context.Context,
	cr *v1alpha1.PasswordPolicy,
) (managed.TypedExternalClient[*v1alpha1.PasswordPolicy], error) {
	e := &external{reader: c.Reader, namespace: c.Namespace, resync: c.Resync, clock: c.Clock, log: c.Logger}
	if e.reader == nil {
		e.reader = c.Kube
	}
	if e.resync <= 0 {
		e.resync = DefaultResync
	}
	if e.clock == nil {
		e.clock = clock.RealClock{}
	}
	if e.log == nil {
		e.log = logging.NewNopLogger()
	}
	if meta.WasDeleted(cr) {
		return e, nil
	}
	if c.Namespace == "" || cr.GetNamespace() != c.Namespace {
		return nil, fmt.Errorf("namespace %q: %w; only the namespace named by --password-policy-namespace may hold one",
			cr.GetNamespace(), ErrNamespace)
	}
	// The config comes through the same uncached reader as the configs the
	// singleton guard compares it with.
	conn, err := rauthyconn.Connect(ctx, e.reader, e.reader, c.Usage, cr)
	if err != nil {
		return nil, err
	}
	e.api, e.backend = conn.API, conn.Backend
	return e, nil
}
