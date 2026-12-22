package rauthyconn_test

import (
	"strings"
	"testing"

	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/rauthyconn"
)

// The backend fingerprint publishes no part of the URL, and userinfo does
// not change which instance it names.
func TestBackendIdentityPublishesNoURL(t *testing.T) {
	t.Parallel()
	a, err := rauthyconn.BackendIdentity("https://operator:syntheticpassword@auth.example.com/syntheticprefix/auth/v1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := rauthyconn.BackendIdentity("https://auth.example.com/syntheticprefix/auth/v1")
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Errorf("userinfo changed the identity: %q != %q", a, b)
	}
	for _, part := range []string{"operator", "syntheticpassword", "auth.example.com", "syntheticprefix"} {
		if strings.Contains(a, part) {
			t.Errorf("identity %q contains %q", a, part)
		}
	}
}

func TestBackendIdentityDistinguishesAPIRootPaths(t *testing.T) {
	t.Parallel()
	for _, paths := range [][2]string{
		{"/a/auth/v1", "/b/auth/v1"},
		{"/auth/v1", "/nested/auth/v1"},
		{"/a%2Fb/auth/v1", "/a/b/auth/v1"},
	} {
		t.Run(paths[0]+" vs "+paths[1], func(t *testing.T) {
			t.Parallel()
			a, err := rauthyconn.BackendIdentity("https://auth.example.com" + paths[0])
			if err != nil {
				t.Fatal(err)
			}
			b, err := rauthyconn.BackendIdentity("https://auth.example.com" + paths[1])
			if err != nil {
				t.Fatal(err)
			}
			if a == b {
				t.Fatalf("different API root paths share backend identity %q", a)
			}
		})
	}
}
