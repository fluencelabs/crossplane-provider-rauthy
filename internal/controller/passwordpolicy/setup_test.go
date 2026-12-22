package passwordpolicy_test

import (
	"testing"
	"time"

	"github.com/crossplane/crossplane-runtime/v2/pkg/controller"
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
// write another reconcile recorded a moment ago is seen, and it keeps the
// allowed namespace and resync interval of the Options and the logger it is
// given, the provider log the refusals point to.
func TestConnectorReadsUncached(t *testing.T) {
	t.Parallel()
	m := manager{client: fake.NewClientBuilder().Build(), reader: fake.NewClientBuilder().Build()}
	po := passwordpolicy.Options{Namespace: "rauthy", Resync: 7 * time.Minute}
	// A pointer, unlike the nop logger, is told apart from any other logger.
	log := &recordedLog{}
	c := passwordpolicy.NewConnector(m, po, log)
	if c.Logger != log {
		t.Error("Connector.Logger is not the logger it was given")
	}
	if c.Reader != m.reader {
		t.Error("Connector.Reader is not the manager's API reader")
	}
	if c.Kube != m.client {
		t.Error("Connector.Kube is not the manager's client")
	}
	if c.Namespace != po.Namespace || c.Resync != po.Resync {
		t.Errorf("Connector has namespace %q and resync %v, want the Options' %q and %v",
			c.Namespace, c.Resync, po.Namespace, po.Resync)
	}
}
