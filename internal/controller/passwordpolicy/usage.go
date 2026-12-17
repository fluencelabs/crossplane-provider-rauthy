package passwordpolicy

import (
	"context"
	"errors"

	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	kube "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/rauthyconn"
)

var errNoNamespace = errors.New(
	"the provider's namespace is unknown (set POD_NAMESPACE or --namespace): " +
		"the ProviderConfigUsage of a cluster-scoped PasswordPolicy is recorded there",
)

// usageTracker records the usage of a cluster-scoped resource. A
// ProviderConfigUsage is namespaced and the stock tracker puts it in the
// resource's namespace, which a cluster-scoped resource does not have, so
// this one puts it in the provider's namespace instead. The usage is still
// controlled by the resource, so it goes with it.
type usageTracker struct {
	tracker   *resource.ProviderConfigUsageTracker
	namespace string
}

// NewUsageTracker returns a tracker that records usages in namespace, the
// provider's own.
func NewUsageTracker(c kube.Client, namespace string) rauthyconn.UsageTracker {
	return &usageTracker{
		tracker:   resource.NewProviderConfigUsageTracker(c, &v1alpha1.ProviderConfigUsage{}),
		namespace: namespace,
	}
}

func (u *usageTracker) Track(ctx context.Context, mg resource.ModernManaged) error {
	if u.namespace == "" {
		return errNoNamespace
	}
	return u.tracker.Track(ctx, inNamespace{ModernManaged: mg, namespace: u.namespace})
}

// inNamespace presents a cluster-scoped resource to the stock tracker as one
// in namespace. The tracker reads the namespace only to place the usage.
type inNamespace struct {
	resource.ModernManaged

	namespace string
}

func (m inNamespace) GetNamespace() string { return m.namespace }
