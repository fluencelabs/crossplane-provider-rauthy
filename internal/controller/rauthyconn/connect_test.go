package rauthyconn_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	xpv2 "github.com/crossplane/crossplane/apis/v2/core/v2"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/rauthyconn"
)

type noUsage struct{}

func (noUsage) Track(context.Context, resource.ModernManaged) error { return nil }

// TestUnusableKeyIsACredentialsError: a Secret without the API key, or with
// one that is blank after trimming, fails Connect as a credentials error, not
// as an unusable url.
func TestUnusableKeyIsACredentialsError(t *testing.T) {
	t.Parallel()
	for name, data := range map[string]map[string][]byte{
		"missing": {"other": []byte("key")},
		"empty":   {"api-key": {}},
		"blank":   {"api-key": []byte(" \n\t")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := connectWithSecret(t, data)
			if err == nil || !strings.Contains(err.Error(), "cannot read the Rauthy API key") {
				t.Errorf("Connect = %v, want a credentials error", err)
			}
			if errors.Is(err, rauthyconn.ErrUnusableURL) {
				t.Errorf("Connect = %v, want no ErrUnusableURL", err)
			}
		})
	}
}

// connectWithSecret connects a PasswordPolicy through a ClusterProviderConfig
// whose credentials Secret holds data.
func connectWithSecret(t *testing.T, data map[string][]byte) (*rauthyconn.Connection, error) {
	t.Helper()
	s := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := v1alpha1.SchemeBuilder.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	pc := &v1alpha1.ClusterProviderConfig{
		Name: "default",
		Spec: v1alpha1.ClusterProviderConfigSpec{
			URL: "https://auth.example.com",
			Credentials: v1alpha1.ProviderCredentials{
				Source: xpv2.CredentialsSourceSecret,
				SecretRef: xpv2.SecretKeySelector{
					SecretReference: xpv2.SecretReference{Namespace: "crossplane-system", Name: "rauthy"},
					Key:             "api-key",
				},
			},
		},
	}
	key := &corev1.Secret{Namespace: "crossplane-system", Name: "rauthy", Data: data}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(pc, key).Build()
	mg := &v1alpha1.PasswordPolicy{
		Namespace: "tenant",
		Name:      "default",
		Spec: v1alpha1.PasswordPolicySpec{ManagedResourceSpec: xpv2.ManagedResourceSpec{
			ProviderConfigReference: &xpv2.ProviderConfigReference{
				Kind: v1alpha1.ClusterProviderConfigKind, Name: "default",
			},
		}},
	}
	return rauthyconn.Connect(t.Context(), c, c, noUsage{}, mg)
}
