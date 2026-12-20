package mrsetup_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/crossplane/crossplane-runtime/v2/pkg/controller"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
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

// The controller of a kind is named after its kind and group.
func TestKindGroupKind(t *testing.T) {
	t.Parallel()
	for gvk, want := range map[schema.GroupVersionKind]string{
		v1alpha1.ClientGroupVersionKind:         "Client.rauthy.fluence.dev",
		v1alpha1.PasswordPolicyGroupVersionKind: "PasswordPolicy.rauthy.fluence.dev",
	} {
		if got := (mrsetup.Kind{GroupVersionKind: gvk}).GroupKind(); got != want {
			t.Errorf("GroupKind() of %v = %q, want %q", gvk, got, want)
		}
	}
}

// openGate records the kinds it is asked to wait for and runs each callback
// at once, as if the CRDs were already present.
type openGate struct{ gvks []schema.GroupVersionKind }

func (g *openGate) Register(fn func(), gvks ...schema.GroupVersionKind) {
	g.gvks = append(g.gvks, gvks...)
	fn()
}

func (*openGate) Set(schema.GroupVersionKind, bool) bool { return true }

// SetupGated waits on the gate for the kind's CRD and then runs setup with
// the options it was given; a setup that fails panics naming the kind.
func TestSetupGated(t *testing.T) {
	t.Parallel()
	k := mrsetup.Kind{GroupVersionKind: v1alpha1.PasswordPolicyGroupVersionKind}
	g := &openGate{}
	o := controller.Options{Gate: g, MaxConcurrentReconciles: 7}
	var ran int
	err := mrsetup.SetupGated(nil, o, k, func(_ ctrl.Manager, got controller.Options) error {
		ran++
		if got.MaxConcurrentReconciles != 7 {
			t.Errorf("setup got MaxConcurrentReconciles %d, want 7", got.MaxConcurrentReconciles)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("SetupGated: %v", err)
	}
	if ran != 1 || !slices.Equal(g.gvks, []schema.GroupVersionKind{k.GroupVersionKind}) {
		t.Errorf("setup ran %d times after registering %v, want once after %v", ran, g.gvks, k.GroupVersionKind)
	}

	failed := errors.New("boom")
	defer func() {
		p, ok := recover().(error)
		if !ok || !errors.Is(p, failed) || !strings.Contains(p.Error(), "PasswordPolicy") {
			t.Errorf("panic = %v, want an error naming PasswordPolicy that wraps %v", p, failed)
		}
	}()
	_ = mrsetup.SetupGated(nil, o, k, func(ctrl.Manager, controller.Options) error { return failed })
}
