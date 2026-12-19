package passwordpolicy

import (
	"context"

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
