package passwordpolicy_test

import (
	"slices"
	"testing"
	"time"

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

// policyGate runs the PasswordPolicy controller setup as soon as it is
// registered, as if its CRD were present, and holds the others back: they
// would reach for the API server the test has none of.
type policyGate struct{}

func (policyGate) Register(setup func(), gvks ...schema.GroupVersionKind) {
	if slices.Contains(gvks, v1alpha1.PasswordPolicyGroupVersionKind) {
		setup()
	}
}

func (policyGate) Set(schema.GroupVersionKind, bool) bool { return true }

// TestSetupGatedPassesOptions: the PasswordPolicy flags given to the
// provider's SetupGated reach the PasswordPolicy controller unchanged. Not
// parallel: it replaces how Setup builds its connector.
//
//nolint:paralleltest // CaptureOptions changes package state.
func TestSetupGatedPassesOptions(t *testing.T) {
	got := passwordpolicy.CaptureOptions(t)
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
	want := passwordpolicy.Options{Resync: 7 * time.Minute, Namespace: "rauthy"}
	o := controller.Options{Logger: logging.NewNopLogger(), Gate: policyGate{}}
	if err = rauthycontroller.SetupGated(mgr, o, want); err != nil {
		t.Fatalf("SetupGated: %v", err)
	}
	if len(*got) != 1 || (*got)[0] != want {
		t.Errorf("PasswordPolicy Setup got %+v, want [%+v]", *got, want)
	}
}
