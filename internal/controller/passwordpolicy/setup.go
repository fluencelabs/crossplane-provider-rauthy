// Package passwordpolicy reconciles the PasswordPolicy managed resource: the
// password policy of a Rauthy instance, which the provider can write but not
// read.
package passwordpolicy

import (
	"context"
	"fmt"
	"time"

	"github.com/crossplane/crossplane-runtime/v2/pkg/controller"
	"github.com/crossplane/crossplane-runtime/v2/pkg/event"
	"github.com/crossplane/crossplane-runtime/v2/pkg/feature"
	"github.com/crossplane/crossplane-runtime/v2/pkg/meta"
	"github.com/crossplane/crossplane-runtime/v2/pkg/ratelimiter"
	"github.com/crossplane/crossplane-runtime/v2/pkg/reconciler/managed"
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	"github.com/crossplane/crossplane-runtime/v2/pkg/statemetrics"
	"k8s.io/utils/clock"
	ctrl "sigs.k8s.io/controller-runtime"
	kube "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/rauthyconn"
)

// DefaultResync is how long a written policy is trusted when Options leave
// Resync unset.
const DefaultResync = time.Hour

// Options configure the PasswordPolicy controller beyond controller.Options.
type Options struct {
	// Namespace is the provider's own namespace, where the usages of
	// PasswordPolicies are recorded.
	Namespace string
	// Resync is how long a written policy is trusted before it is written
	// again with an unchanged spec. Nothing else corrects a change made in
	// Rauthy, which the provider cannot read.
	Resync time.Duration
}

// SetupGated adds the PasswordPolicy controller once its CRD is present.
func SetupGated(mgr ctrl.Manager, o controller.Options, po Options) error {
	o.Gate.Register(func() {
		if err := Setup(mgr, o, po); err != nil {
			panic(fmt.Errorf("cannot set up the PasswordPolicy controller: %w", err))
		}
	}, v1alpha1.PasswordPolicyGroupVersionKind)
	return nil
}

// Setup adds a controller that reconciles PasswordPolicy managed resources.
func Setup(mgr ctrl.Manager, o controller.Options, po Options) error {
	name := managed.ControllerName(v1alpha1.PasswordPolicyGroupKind)
	log := o.Logger.WithValues("controller", name)
	opts := []managed.ReconcilerOption{
		managed.WithTypedExternalConnector[*v1alpha1.PasswordPolicy](&Connector{
			Kube:   mgr.GetClient(),
			Reader: mgr.GetAPIReader(),
			Usage:  NewUsageTracker(mgr.GetClient(), po.Namespace),
			Resync: po.Resync,
		}),
		managed.WithLogger(log),
		managed.WithPollInterval(o.PollInterval),
		//nolint:staticcheck // crossplane-runtime has not moved to the new events API yet.
		managed.WithRecorder(event.NewAPIRecorder(mgr.GetEventRecorderFor(name))),
	}
	if o.Features.Enabled(feature.EnableBetaManagementPolicies) {
		opts = append(opts, managed.WithManagementPolicies())
	}
	if o.Features.Enabled(feature.EnableAlphaChangeLogs) {
		opts = append(opts, managed.WithChangeLogger(o.ChangeLogOptions.ChangeLogger))
	}
	if o.MetricOptions != nil {
		opts = append(opts, managed.WithMetricRecorder(o.MetricOptions.MRMetrics))
		if o.MetricOptions.MRStateMetrics != nil {
			rec := statemetrics.NewMRStateRecorder(
				mgr.GetClient(), o.Logger, o.MetricOptions.MRStateMetrics, &v1alpha1.PasswordPolicyList{},
				o.MetricOptions.PollStateMetricInterval,
			)
			if err := mgr.Add(rec); err != nil {
				return fmt.Errorf("cannot register the PasswordPolicy state metrics recorder: %w", err)
			}
		}
	}

	r := managed.NewReconciler(mgr, resource.ManagedKind(v1alpha1.PasswordPolicyGroupVersionKind), opts...)

	if err := ctrl.NewControllerManagedBy(mgr).
		Named(name).
		WithOptions(o.ForControllerRuntime()).
		WithEventFilter(resource.DesiredStateChanged()).
		For(&v1alpha1.PasswordPolicy{}).
		Complete(ratelimiter.NewReconciler(name, r, o.GlobalRateLimiter)); err != nil {
		return fmt.Errorf("cannot build the PasswordPolicy controller: %w", err)
	}
	return nil
}

// Connector builds an external client from a PasswordPolicy's
// ClusterProviderConfig.
type Connector struct {
	// Kube is the manager's (cached) client.
	Kube kube.Client
	// Reader reads from the API server without a cache: the API key, and the
	// PasswordPolicies and configs the singleton guard compares. Kube is
	// used when it is nil.
	Reader kube.Reader
	Usage  rauthyconn.UsageTracker
	// Resync is DefaultResync when zero.
	Resync time.Duration
	// Clock stamps writes and ages them. Nil uses real time.
	Clock clock.PassiveClock
}

// Connect resolves the ClusterProviderConfig, reads the API key and returns a
// client for that Rauthy instance. A deleted resource gets a client that
// needs none of them: deletion leaves Rauthy alone.
func (c *Connector) Connect(
	ctx context.Context,
	cr *v1alpha1.PasswordPolicy,
) (managed.TypedExternalClient[*v1alpha1.PasswordPolicy], error) {
	e := &external{reader: c.Reader, resync: c.Resync, clock: c.Clock}
	if e.reader == nil {
		e.reader = c.Kube
	}
	if e.resync <= 0 {
		e.resync = DefaultResync
	}
	if e.clock == nil {
		e.clock = clock.RealClock{}
	}
	if meta.WasDeleted(cr) {
		return e, nil
	}
	conn, err := rauthyconn.Connect(ctx, c.Kube, e.reader, c.Usage, cr)
	if err != nil {
		return nil, err
	}
	e.api, e.backend, e.config = conn.API, conn.Backend, conn.Config.Name
	return e, nil
}
