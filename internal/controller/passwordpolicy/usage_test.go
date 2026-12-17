package passwordpolicy_test

import (
	"testing"

	xpv2 "github.com/crossplane/crossplane/apis/v2/core/v2"
	kube "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
)

// TestUsageInProviderNamespace: the usage of a cluster-scoped
// PasswordPolicy is recorded in the provider's namespace and controlled by
// the PasswordPolicy, so it goes with it.
func TestUsageInProviderNamespace(t *testing.T) {
	t.Parallel()
	cr := newPolicy("default", 0)
	kc := fake.NewClientBuilder().WithScheme(scheme(t)).WithObjects(cr.DeepCopy()).Build()
	if err := passwordpolicy.NewUsageTracker(kc, providerNamespace).Track(t.Context(), cr); err != nil {
		t.Fatalf("Track: %v", err)
	}

	pcu := &v1alpha1.ProviderConfigUsage{}
	if err := kc.Get(t.Context(), kube.ObjectKey{Namespace: providerNamespace, Name: string(cr.UID)}, pcu); err != nil {
		t.Fatalf("get the ProviderConfigUsage: %v", err)
	}
	if ref := pcu.ProviderConfigReference; ref.Kind != v1alpha1.ClusterProviderConfigKind || ref.Name != "default" {
		t.Errorf("providerConfigRef = %+v, want ClusterProviderConfig default", ref)
	}
	if got := pcu.GetLabels()[xpv2.LabelKeyProviderName]; got != "default" {
		t.Errorf("label %s = %q, want default", xpv2.LabelKeyProviderName, got)
	}
	owners := pcu.GetOwnerReferences()
	if len(owners) != 1 || owners[0].Kind != v1alpha1.PasswordPolicyKind || owners[0].UID != cr.UID ||
		owners[0].Controller == nil || !*owners[0].Controller {
		t.Errorf("ownerReferences = %+v, want the PasswordPolicy as controller", owners)
	}
}

// TestUsageWithoutNamespace: without the provider's namespace there is
// nowhere to record the usage, and the resource is not reconciled.
func TestUsageWithoutNamespace(t *testing.T) {
	t.Parallel()
	cr := newPolicy("default", 0)
	kc := fake.NewClientBuilder().WithScheme(scheme(t)).Build()
	if err := passwordpolicy.NewUsageTracker(kc, "").Track(t.Context(), cr); err == nil {
		t.Fatal("Track succeeded without a namespace")
	}
	l := &v1alpha1.ProviderConfigUsageList{}
	if err := kc.List(t.Context(), l); err != nil || len(l.Items) != 0 {
		t.Errorf("usages = %v (%v), want none", l.Items, err)
	}
}

// TestConnectTracksUsage: Connect records the usage before it uses the
// config.
func TestConnectTracksUsage(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.connect(t, newPolicy("default", 0))
	if n := h.usage.n.Load(); n != 1 {
		t.Errorf("usage tracked %d times, want 1", n)
	}
}
