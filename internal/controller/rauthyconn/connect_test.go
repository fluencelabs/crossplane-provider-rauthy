package rauthyconn_test

import (
	"context"
	"errors"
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

// TestBackendFailureIsUnusableURL: when no backend can be derived from the
// url of a client that was built, Connect and BackendOf both report the url
// as unusable. Not parallel: it replaces the backend derivation.
//
//nolint:paralleltest // SetBackendIdentity changes package state.
func TestBackendFailureIsUnusableURL(t *testing.T) {
	rauthyconn.SetBackendIdentity(t, func(string) (string, error) { return "", errors.New("no identity") })
	const url = "https://auth.example.com"

	if _, err := rauthyconn.BackendOf(url); !errors.Is(err, rauthyconn.ErrUnusableURL) {
		t.Errorf("BackendOf = %v, want ErrUnusableURL", err)
	}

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
			URL: url,
			Credentials: v1alpha1.ProviderCredentials{
				Source: xpv2.CredentialsSourceSecret,
				SecretRef: xpv2.SecretKeySelector{
					SecretReference: xpv2.SecretReference{Namespace: "crossplane-system", Name: "rauthy"},
					Key:             "api-key",
				},
			},
		},
	}
	key := &corev1.Secret{
		Namespace: "crossplane-system",
		Name:      "rauthy",
		Data:      map[string][]byte{"api-key": []byte("key")},
	}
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
	if _, err := rauthyconn.Connect(t.Context(), c, c, noUsage{}, mg); !errors.Is(err, rauthyconn.ErrUnusableURL) {
		t.Errorf("Connect = %v, want ErrUnusableURL", err)
	}
}
