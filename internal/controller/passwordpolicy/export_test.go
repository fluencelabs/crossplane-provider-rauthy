package passwordpolicy

import (
	"context"
	"testing"

	"github.com/crossplane/crossplane-runtime/v2/pkg/logging"
	kube "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
)

// Differences exposes differences to the external tests.
//
//nolint:gochecknoglobals // A test hook.
var Differences = differences

// NewConnector exposes newConnector to the external tests.
//
//nolint:gochecknoglobals // A test hook.
var NewConnector = newConnector

// CheckSingleton runs the singleton guard of a client that allows namespace
// and reads through r.
func CheckSingleton(ctx context.Context, r kube.Reader, namespace string, cr *v1alpha1.PasswordPolicy) error {
	e := &external{reader: r, namespace: namespace, log: logging.NewNopLogger()}
	return e.checkSingleton(ctx, cr)
}

// CaptureOptions records the Options each Setup is given until t ends. Tests
// that call it must not run in parallel.
func CaptureOptions(t *testing.T) *[]Options {
	t.Helper()
	var got []Options
	old := connectorFor
	connectorFor = func(m clients, po Options, log logging.Logger) *Connector {
		got = append(got, po)
		return old(m, po, log)
	}
	t.Cleanup(func() { connectorFor = old })
	return &got
}
