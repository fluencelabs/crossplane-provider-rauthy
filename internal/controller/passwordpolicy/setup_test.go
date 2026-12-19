package passwordpolicy_test

import (
	"testing"

	"github.com/crossplane/crossplane-runtime/v2/pkg/controller"
	"github.com/crossplane/crossplane-runtime/v2/pkg/logging"
	kube "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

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

// manager hands out a cached client and an uncached reader that tell apart.
type manager struct {
	client kube.Client
	reader kube.Reader
}

func (m manager) GetClient() kube.Client    { return m.client }
func (m manager) GetAPIReader() kube.Reader { return m.reader }

// TestConnectorReadsUncached: the Connector Setup builds reads the guard's
// PasswordPolicies and configs through the manager's uncached reader, so a
// write another reconcile recorded a moment ago is seen.
func TestConnectorReadsUncached(t *testing.T) {
	t.Parallel()
	m := manager{client: fake.NewClientBuilder().Build(), reader: fake.NewClientBuilder().Build()}
	c := passwordpolicy.NewConnector(m, passwordpolicy.Options{Namespace: "rauthy"}, logging.NewNopLogger())
	if c.Reader != m.reader {
		t.Error("Connector.Reader is not the manager's API reader")
	}
	if c.Kube != m.client {
		t.Error("Connector.Kube is not the manager's client")
	}
}
