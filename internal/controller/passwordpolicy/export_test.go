package passwordpolicy

import (
	"context"
	"testing"

	"github.com/crossplane/crossplane-runtime/v2/pkg/logging"
	"github.com/crossplane/crossplane-runtime/v2/pkg/reconciler/managed"
	"github.com/fluencelabs/rauthy-go"
	kube "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
)

// Differences exposes differences to the external tests.
//
//nolint:gochecknoglobals // A test hook.
var Differences = differences

// Kind exposes kind to the external tests.
//
//nolint:gochecknoglobals // A test hook.
var Kind = kind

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

// SetAPI makes e, a client Connector.Connect returned, write through update
// instead of its Rauthy client.
func SetAPI(
	e managed.TypedExternalClient[*v1alpha1.PasswordPolicy],
	update func(context.Context, rauthy.PasswordPolicy) (*rauthy.PasswordPolicy, error),
) {
	e.(*external).api = apiFunc(update)
}

type apiFunc func(context.Context, rauthy.PasswordPolicy) (*rauthy.PasswordPolicy, error)

func (f apiFunc) UpdatePasswordPolicy(ctx context.Context, req rauthy.PasswordPolicy) (*rauthy.PasswordPolicy, error) {
	return f(ctx, req)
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
