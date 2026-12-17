package passwordpolicy_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crossplane/crossplane-runtime/v2/pkg/reconciler/managed"
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	xpv2 "github.com/crossplane/crossplane/apis/v2/core/v2"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	clocktesting "k8s.io/utils/clock/testing"
	kube "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
)

const (
	providerNamespace = "crossplane-system"
	policyNamespace   = "rauthy"
	testResync        = time.Hour
)

func scheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := v1alpha1.SchemeBuilder.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return s
}

func providerConfig(name, url string) *v1alpha1.ClusterProviderConfig {
	return &v1alpha1.ClusterProviderConfig{
		Name: name,
		Spec: v1alpha1.ClusterProviderConfigSpec{
			URL: url,
			Credentials: v1alpha1.ProviderCredentials{
				Source: xpv2.CredentialsSourceSecret,
				SecretRef: xpv2.SecretKeySelector{
					SecretReference: xpv2.SecretReference{Namespace: providerNamespace, Name: "rauthy-policy"},
					Key:             "api-key",
				},
			},
		},
	}
}

func apiKeySecret() *corev1.Secret {
	return &corev1.Secret{
		Namespace: providerNamespace,
		Name:      "rauthy-policy",
		Data:      map[string][]byte{"api-key": []byte(testKey + "\n")},
	}
}

//nolint:gochecknoglobals // A fixed creation time orders the test objects.
var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// newPolicy is a PasswordPolicy named name in policyNamespace using the
// config "default", created age before epoch.
func newPolicy(name string, age time.Duration, mods ...func(*v1alpha1.PasswordPolicy)) *v1alpha1.PasswordPolicy {
	cr := &v1alpha1.PasswordPolicy{
		Namespace:         policyNamespace,
		Name:              name,
		CreationTimestamp: metav1.NewTime(epoch.Add(-age)),
		Spec: v1alpha1.PasswordPolicySpec{
			ManagedResourceSpec: xpv2.ManagedResourceSpec{
				ProviderConfigReference: &xpv2.ProviderConfigReference{
					Kind: v1alpha1.ClusterProviderConfigKind, Name: "default",
				},
				ManagementPolicies: xpv2.ManagementPolicies{xpv2.ManagementActionAll},
			},
			ForProvider: v1alpha1.PasswordPolicyParameters{
				LengthMin:     12,
				LengthMax:     64,
				IncludeDigits: new(int32(1)),
			},
		},
	}
	cr.SetGroupVersionKind(v1alpha1.PasswordPolicyGroupVersionKind)
	for _, m := range mods {
		m(cr)
	}
	cr.UID = types.UID("uid-" + cr.Namespace + "-" + cr.Name)
	return cr
}

// usageCalls counts Track calls and never fails.
type usageCalls struct{ n atomic.Int32 }

func (u *usageCalls) Track(context.Context, resource.ModernManaged) error {
	u.n.Add(1)
	return nil
}

// harness is one test's provider: a fake API server holding the config
// "default" for the fake Rauthy and its API key, and a connector with a fake
// clock.
type harness struct {
	f     *fakeRauthy
	kube  kube.Client
	clock *clocktesting.FakeClock
	usage *usageCalls
	conn  *passwordpolicy.Connector
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	f := newFakeRauthy(t)
	h := &harness{
		f: f,
		kube: fake.NewClientBuilder().
			WithScheme(scheme(t)).
			WithObjects(providerConfig("default", f.srv.URL), apiKeySecret()).
			Build(),
		clock: clocktesting.NewFakeClock(epoch),
		usage: &usageCalls{},
	}
	h.conn = &passwordpolicy.Connector{Kube: h.kube, Usage: h.usage, Resync: testResync, Clock: h.clock}
	return h
}

func (h *harness) connect(
	t *testing.T,
	cr *v1alpha1.PasswordPolicy,
) managed.TypedExternalClient[*v1alpha1.PasswordPolicy] {
	t.Helper()
	e, err := h.conn.Connect(context.Background(), cr)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	return e
}

func (h *harness) observe(t *testing.T, cr *v1alpha1.PasswordPolicy) managed.ExternalObservation {
	t.Helper()
	o, err := h.connect(t, cr).Observe(context.Background(), cr)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	return o
}

func (h *harness) update(t *testing.T, cr *v1alpha1.PasswordPolicy) error {
	t.Helper()
	_, err := h.connect(t, cr).Update(context.Background(), cr)
	return err
}

func (h *harness) mustUpdate(t *testing.T, cr *v1alpha1.PasswordPolicy) {
	t.Helper()
	if err := h.update(t, cr); err != nil {
		t.Fatalf("Update: %v", err)
	}
}

func ready(cr *v1alpha1.PasswordPolicy) xpv2.Condition { return cr.GetCondition(xpv2.TypeReady) }

func wantErr(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("error = %v, want %v", err, target)
	}
}
