package rauthyconn

import "testing"

// SetBackendIdentity makes backend derivation use f until t ends. Tests that
// call it must not run in parallel.
func SetBackendIdentity(t *testing.T, f func(string) (string, error)) {
	t.Helper()
	old := backendIdentity
	backendIdentity = f
	t.Cleanup(func() { backendIdentity = old })
}
