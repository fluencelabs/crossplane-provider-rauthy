package passwordpolicy_test

import (
	"testing"

	"github.com/crossplane/crossplane-runtime/v2/pkg/controller"

	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/mrsetup"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
)

// TestOneReconcileAtATime: the PasswordPolicy controller reconciles one
// resource at a time whatever the provider-wide limit, so two resources
// cannot both pass the singleton guard before either records its write.
func TestOneReconcileAtATime(t *testing.T) {
	t.Parallel()
	o := controller.Options{MaxConcurrentReconciles: 10}
	if got := mrsetup.ControllerOptions(o, passwordpolicy.Kind()).MaxConcurrentReconciles; got != 1 {
		t.Errorf("MaxConcurrentReconciles = %d, want 1", got)
	}
}
