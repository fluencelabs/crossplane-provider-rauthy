// Package mrsetup builds the controller of a managed resource kind the way
// every kind of this provider is built.
package mrsetup

import (
	"fmt"
	"slices"

	"github.com/crossplane/crossplane-runtime/v2/pkg/controller"
	"github.com/crossplane/crossplane-runtime/v2/pkg/event"
	"github.com/crossplane/crossplane-runtime/v2/pkg/feature"
	"github.com/crossplane/crossplane-runtime/v2/pkg/logging"
	"github.com/crossplane/crossplane-runtime/v2/pkg/ratelimiter"
	"github.com/crossplane/crossplane-runtime/v2/pkg/reconciler/managed"
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	"github.com/crossplane/crossplane-runtime/v2/pkg/statemetrics"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	crcontroller "sigs.k8s.io/controller-runtime/pkg/controller"
)

// Kind is a managed resource kind the provider reconciles.
type Kind struct {
	GroupVersionKind schema.GroupVersionKind
	// Object is an empty resource of the kind, which the controller watches.
	Object resource.Managed
	// List is an empty list of the kind, which the state metrics count.
	List resource.ManagedList
	// MaxConcurrentReconciles, when positive, replaces the limit of
	// controller.Options for this kind alone.
	MaxConcurrentReconciles int
}

// GroupKind is the kind and group of k, such as Client.rauthy.fluence.dev,
// which names its controller as managed.ControllerName takes it.
func (k Kind) GroupKind() string {
	return k.GroupVersionKind.GroupKind().String()
}

// SetupGated runs setup once k's CRD is present, through the gate of o. A
// setup that fails then panics, since the gate has no way to return an error.
func SetupGated(
	mgr ctrl.Manager, o controller.Options, k Kind, setup func(ctrl.Manager, controller.Options) error,
) error {
	o.Gate.Register(func() {
		if err := setup(mgr, o); err != nil {
			panic(fmt.Errorf("cannot set up the %s controller: %w", k.GroupVersionKind.Kind, err))
		}
	}, k.GroupVersionKind)
	return nil
}

// ControllerOptions are the controller-runtime options of k's controller.
func ControllerOptions(o controller.Options, k Kind) crcontroller.Options {
	co := o.ForControllerRuntime()
	if k.MaxConcurrentReconciles > 0 {
		co.MaxConcurrentReconciles = k.MaxConcurrentReconciles
	}
	return co
}

// Logger is the log of k's controller, which Setup hands to the reconciler.
func Logger(o controller.Options, k Kind) logging.Logger {
	return o.Logger.WithValues("controller", managed.ControllerName(k.GroupKind()))
}

// Setup adds a controller for k whose reconciler is built with opts, which
// carry the connector, plus the logging, events, poll interval, metrics and
// feature flags of o. The controller runs with ControllerOptions.
func Setup(mgr ctrl.Manager, o controller.Options, k Kind, opts ...managed.ReconcilerOption) error {
	name := managed.ControllerName(k.GroupKind())
	opts = append(slices.Clone(opts),
		managed.WithLogger(Logger(o, k)),
		managed.WithPollInterval(o.PollInterval),
		//nolint:staticcheck // crossplane-runtime has not moved to the new events API yet.
		managed.WithRecorder(event.NewAPIRecorder(mgr.GetEventRecorderFor(name))),
	)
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
				mgr.GetClient(), o.Logger, o.MetricOptions.MRStateMetrics, k.List,
				o.MetricOptions.PollStateMetricInterval,
			)
			if err := mgr.Add(rec); err != nil {
				return fmt.Errorf("cannot register the %s state metrics recorder: %w", k.GroupVersionKind.Kind, err)
			}
		}
	}

	r := managed.NewReconciler(mgr, resource.ManagedKind(k.GroupVersionKind), opts...)

	if err := ctrl.NewControllerManagedBy(mgr).
		Named(name).
		WithOptions(ControllerOptions(o, k)).
		WithEventFilter(resource.DesiredStateChanged()).
		For(k.Object).
		Complete(ratelimiter.NewReconciler(name, r, o.GlobalRateLimiter)); err != nil {
		return fmt.Errorf("cannot build the %s controller: %w", k.GroupVersionKind.Kind, err)
	}
	return nil
}
