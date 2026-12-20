package v1alpha1_test

import (
	"testing"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
)

// TestClientGroupKind: the exported ClientGroupKind shipped in v0.2.0 stays,
// with the value it had, for code that imports it.
func TestClientGroupKind(t *testing.T) {
	t.Parallel()
	if got, want := v1alpha1.ClientGroupKind, "Client.rauthy.fluence.dev"; got != want {
		t.Errorf("ClientGroupKind = %q, want %q", got, want)
	}
}
