package controller_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/crossplane/crossplane-runtime/v2/pkg/controller"
	"github.com/crossplane/crossplane-runtime/v2/pkg/logging"
	"github.com/crossplane/crossplane-runtime/v2/pkg/reconciler/managed"
	"github.com/crossplane/crossplane-runtime/v2/pkg/statemetrics"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	kube "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	crconfig "sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis"
	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	rauthycontroller "github.com/fluencelabs/crossplane-provider-rauthy/internal/controller"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
)

// openGate runs every controller setup as soon as it is registered, as if
// every CRD were present.
type openGate struct{}

func (openGate) Register(setup func(), _ ...schema.GroupVersionKind) { setup() }

func (openGate) Set(schema.GroupVersionKind, bool) bool { return true }

// recordingManager hands the state metrics recorders added to it to the test
// instead of running them, and gives them its client.
type recordingManager struct {
	ctrl.Manager

	client    kube.Client
	recorders []*statemetrics.MRStateRecorder
}

func (m *recordingManager) GetClient() kube.Client { return m.client }

func (m *recordingManager) Add(r manager.Runnable) error {
	if rec, ok := r.(*statemetrics.MRStateRecorder); ok {
		m.recorders = append(m.recorders, rec)
		return nil
	}
	return m.Manager.Add(r)
}

// TestStateMetricsCountEveryManagedKind: with the state metrics the provider
// always enables, every managed resource controller adds a recorder whose list
// the provider's scheme knows under its kind, and one Record over it counts
// that kind.
func TestStateMetricsCountEveryManagedKind(t *testing.T) {
	t.Parallel()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{clientgoscheme.AddToScheme, apis.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	kinds := []schema.GroupVersionKind{v1alpha1.ClientGroupVersionKind, v1alpha1.PasswordPolicyGroupVersionKind}
	mapper := meta.NewDefaultRESTMapper(nil)
	for _, gvk := range kinds {
		mapper.Add(gvk, meta.RESTScopeNamespace)
	}
	// The manager is never started, and its mapper is static, so nothing
	// dials this address. Controller names are checked across the process,
	// and -count=N re-runs and TestSetupGatedRegistersEveryManagedKind's
	// ClusterProviderConfig controller build the same names in it.
	mgr, err := ctrl.NewManager(&rest.Config{Host: "http://127.0.0.1:1"}, ctrl.Options{
		Scheme:         scheme,
		Metrics:        metricsserver.Options{BindAddress: "0"},
		MapperProvider: func(*rest.Config, *http.Client) (meta.RESTMapper, error) { return mapper, nil },
		Controller:     crconfig.Controller{SkipNameValidation: new(true)},
	})
	if err != nil {
		t.Fatal(err)
	}
	rm := &recordingManager{Manager: mgr, client: fake.NewClientBuilder().WithScheme(scheme).Build()}
	state := statemetrics.NewMRStateMetrics()
	o := controller.Options{
		Logger: logging.NewNopLogger(),
		Gate:   openGate{},
		MetricOptions: &controller.MetricOptions{
			PollStateMetricInterval: time.Minute,
			MRMetrics:               managed.NewMRMetricRecorder(),
			MRStateMetrics:          state,
		},
	}
	if err = rauthycontroller.SetupGated(rm, o, passwordpolicy.Options{}); err != nil {
		t.Fatalf("SetupGated: %v", err)
	}
	if len(rm.recorders) != len(kinds) {
		t.Fatalf("%d state metrics recorders, want one for each of %v", len(rm.recorders), kinds)
	}
	for _, rec := range rm.recorders {
		if rerr := rec.Record(t.Context()); rerr != nil {
			t.Errorf("Record: %v", rerr)
		}
	}
	for _, gvk := range kinds {
		if !state.Exists.Delete(map[string]string{"gvk": gvk.String()}) {
			t.Errorf("no recorder counted %v", gvk)
		}
	}
}
