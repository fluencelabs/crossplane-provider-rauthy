package controller_test

import (
	"slices"
	"testing"

	"github.com/crossplane/crossplane-runtime/v2/pkg/controller"
	"github.com/crossplane/crossplane-runtime/v2/pkg/logging"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	crconfig "sigs.k8s.io/controller-runtime/pkg/config"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis"
	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	rauthycontroller "github.com/fluencelabs/crossplane-provider-rauthy/internal/controller"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
)

// recordingGate records the kinds controllers wait for and never opens.
type recordingGate struct{ gvks []schema.GroupVersionKind }

func (g *recordingGate) Register(_ func(), gvks ...schema.GroupVersionKind) {
	g.gvks = append(g.gvks, gvks...)
}

func (*recordingGate) Set(schema.GroupVersionKind, bool) bool { return false }

// TestSetupGatedRegistersEveryManagedKind: every managed resource controller
// waits on the gate for its CRD, so none is left out of the provider.
func TestSetupGatedRegistersEveryManagedKind(t *testing.T) {
	t.Parallel()
	scheme := runtime.NewScheme()
	if err := apis.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	// The manager is never started, so nothing dials this address.
	// Controller names are checked across the process, and a -count=N re-run
	// builds the same ones again.
	mgr, err := ctrl.NewManager(&rest.Config{Host: "http://127.0.0.1:1"}, ctrl.Options{
		Scheme:     scheme,
		Metrics:    metricsserver.Options{BindAddress: "0"},
		Controller: crconfig.Controller{SkipNameValidation: new(true)},
	})
	if err != nil {
		t.Fatal(err)
	}
	g := &recordingGate{}
	o := controller.Options{Logger: logging.NewNopLogger(), Gate: g}
	if err = rauthycontroller.SetupGated(mgr, o, passwordpolicy.Options{}); err != nil {
		t.Fatalf("SetupGated: %v", err)
	}
	for _, want := range []schema.GroupVersionKind{
		v1alpha1.ClientGroupVersionKind,
		v1alpha1.PasswordPolicyGroupVersionKind,
	} {
		if !slices.Contains(g.gvks, want) {
			t.Errorf("registered %v, want %v among them", g.gvks, want)
		}
	}
}
