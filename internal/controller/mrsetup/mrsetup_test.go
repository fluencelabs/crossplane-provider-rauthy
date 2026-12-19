package mrsetup_test

import (
	"testing"

	"github.com/crossplane/crossplane-runtime/v2/pkg/controller"

	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/mrsetup"
)

// A kind's own limit replaces the provider-wide one; without one the
// provider-wide limit applies.
func TestControllerOptionsConcurrency(t *testing.T) {
	t.Parallel()
	o := controller.Options{MaxConcurrentReconciles: 10}
	if got := mrsetup.ControllerOptions(o, mrsetup.Kind{}).MaxConcurrentReconciles; got != 10 {
		t.Errorf("no kind limit: MaxConcurrentReconciles = %d, want 10", got)
	}
	k := mrsetup.Kind{MaxConcurrentReconciles: 1}
	if got := mrsetup.ControllerOptions(o, k).MaxConcurrentReconciles; got != 1 {
		t.Errorf("kind limit 1: MaxConcurrentReconciles = %d, want 1", got)
	}
}
