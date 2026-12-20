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
			_, err := connectWithSecret(t, "https://auth.example.com", data)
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
// with url whose credentials Secret holds data.
func connectWithSecret(t *testing.T, url string, data map[string][]byte) (*rauthyconn.Connection, error) {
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
