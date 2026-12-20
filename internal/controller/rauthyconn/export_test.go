package rauthyconn

import (
	"testing"

	"github.com/fluencelabs/rauthy-go"
)

// SetBackendIdentity makes backend derivation use f until t ends. Tests that
// call it must not run in parallel.
func SetBackendIdentity(t *testing.T, f func(string) (string, error)) {
	t.Helper()
	old := backendIdentity
	backendIdentity = f
	t.Cleanup(func() { backendIdentity = old })
}

// NewClient is newClient, the client every controller gets from Connect.
func NewClient(baseURL, key string) (*rauthy.Client, error) {
	return newClient(baseURL, key)
}
