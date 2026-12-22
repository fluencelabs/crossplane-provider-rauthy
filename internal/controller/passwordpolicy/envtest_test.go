//go:build envtest

package passwordpolicy_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crossplane/crossplane-runtime/v2/pkg/controller"
	"github.com/crossplane/crossplane-runtime/v2/pkg/feature"
	"github.com/crossplane/crossplane-runtime/v2/pkg/logging"
	"github.com/crossplane/crossplane-runtime/v2/pkg/ratelimiter"
	"github.com/crossplane/crossplane-runtime/v2/pkg/reconciler/managed"
	xpv2 "github.com/crossplane/crossplane/apis/v2/core/v2"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	kube "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
)

// The test below runs the controller as SetupGated builds it against a real
// kube-apiserver and etcd started by envtest, with the CRDs from package/crds
// installed, and the fake Rauthy. Run it with `make test.envtest`.

//nolint:gochecknoglobals // TestMain starts one API server for the whole package.
var envCfg *rest.Config

func TestMain(m *testing.M) {
	logf.SetLogger(logr.Discard())
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "..", "package", "crds")},
		ErrorIfCRDPathMissing: true,
	}
	cfg, err := env.Start()
	if err != nil {
		fmt.Fprintf(os.Stderr, "start envtest (is KUBEBUILDER_ASSETS set? see `make test.envtest`): %v\n", err)
		os.Exit(1)
	}
	envCfg = cfg
	code := m.Run()
	if err = env.Stop(); err != nil {
		fmt.Fprintf(os.Stderr, "stop envtest: %v\n", err)
	}
	os.Exit(code)
}

// TestEnvPasswordPolicyLifecycle: the policy is written once and becomes
// Ready, its usage is recorded beside it, it is written again after the
// resync, one in a namespace the provider does not allow is refused, a second
// PasswordPolicy for the same Rauthy is refused until the first is deleted,
// and deleting sends nothing to Rauthy.
func TestEnvPasswordPolicyLifecycle(t *testing.T) {
	ctx := t.Context()
	const resync = 5 * time.Second
	kc, err := kube.New(envCfg, kube.Options{Scheme: scheme(t)})
	if err != nil {
		t.Fatal(err)
	}
	f := newFakeRauthy(t)
	const otherNamespace = "elsewhere"
	for _, ns := range []string{providerNamespace, policyNamespace, otherNamespace} {
		mustCreate(t, kc, &corev1.Namespace{Name: ns})
	}
	mustCreate(t, kc, apiKeySecret())
	mustCreate(t, kc, providerConfig("default", f.srv.URL))
	startManager(t, passwordpolicy.Options{Resync: resync, Namespace: policyNamespace})

	first := envPolicy(policyNamespace, "first", 12)
	mustCreate(t, kc, first)
	eventually(t, "the first PasswordPolicy to become Ready", func() bool {
		return condition(t, kc, first, xpv2.TypeReady).Status == corev1.ConditionTrue
	})
	if p := f.stored(); p == nil || p.LengthMin != 12 || p.ValidDays != nil {
		t.Errorf("Rauthy holds %+v, want the spec", p)
	}
	got := get(t, kc, first)
	if got.Status.Backend == "" || got.Status.AtProvider.AppliedHash == "" {
		t.Errorf("status = %+v, want the write recorded", got.Status)
	}
	pcu := &v1alpha1.ProviderConfigUsage{}
	key := kube.ObjectKey{Namespace: policyNamespace, Name: string(got.UID)}
	if err = kc.Get(ctx, key, pcu); err != nil {
		t.Errorf("get the ProviderConfigUsage beside the PasswordPolicy: %v", err)
	} else if o := pcu.GetOwnerReferences(); len(o) != 1 || o[0].UID != got.UID {
		t.Errorf("ProviderConfigUsage owners = %+v, want the PasswordPolicy", o)
	}

	puts := f.count("PUT")
	checkNotRewritten(t, kc, first, got.Status.AtProvider.AppliedAt)
	eventually(t, "the resync write", func() bool {
		at := get(t, kc, first).Status.AtProvider.AppliedAt
		return f.count("PUT") > puts && at != nil && got.Status.AtProvider.AppliedAt.Before(at)
	})

	outside := envPolicy(otherNamespace, "outside", 30)
	mustCreate(t, kc, outside)
	eventually(t, "the PasswordPolicy outside the namespace to be refused", func() bool {
		return refused(t, kc, outside, passwordpolicy.ErrNamespace)
	})

	second := envPolicy(policyNamespace, "second", 20)
	mustCreate(t, kc, second)
	eventually(t, "the second PasswordPolicy to be refused", func() bool {
		return refused(t, kc, second, passwordpolicy.ErrSingleton)
	})
	if p := f.stored(); p == nil || p.LengthMin != 12 {
		t.Errorf("Rauthy holds %+v, want the first policy", p)
	}
	if fin := get(t, kc, outside).Finalizers; len(fin) != 0 {
		t.Errorf("finalizers = %v on the refused PasswordPolicy, want none", fin)
	}

	if err = kc.Delete(ctx, first); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the first PasswordPolicy to be gone", func() bool { return get(t, kc, first) == nil })
	poke(t, kc, second)
	eventually(t, "the second PasswordPolicy to become Ready", func() bool {
		return condition(t, kc, second, xpv2.TypeReady).Status == corev1.ConditionTrue
	})
	if p := f.stored(); p == nil || p.LengthMin != 20 {
		t.Errorf("Rauthy holds %+v, want the second policy", p)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if !strings.HasPrefix(c, "PUT ") {
			t.Errorf("Rauthy saw %q, want only PUTs", c)
		}
	}
}

// TestEnvPausedPolicyIsNotWritten: with management policies enabled, as the
// provider runs by default, a PasswordPolicy whose managementPolicies is the
// empty list is paused: it is marked so and nothing is written to Rauthy.
// The pause is crossplane-runtime's, which returns before Connect, so this
// pins the runtime's behaviour under the provider's default flags; that the
// provider itself accepts the empty list is TestManagementPoliciesExpected.
func TestEnvPausedPolicyIsNotWritten(t *testing.T) {
	const (
		providerNS = "paused-system"
		policyNS   = "paused"
	)
	kc, err := kube.New(envCfg, kube.Options{Scheme: scheme(t)})
	if err != nil {
		t.Fatal(err)
	}
	f := newFakeRauthy(t)
	for _, ns := range []string{providerNS, policyNS} {
		mustCreate(t, kc, &corev1.Namespace{Name: ns})
	}
	secret := apiKeySecret()
	secret.Namespace = providerNS
	mustCreate(t, kc, secret)
	pc := providerConfig("paused", f.srv.URL)
	pc.Spec.Credentials.SecretRef.Namespace = providerNS
	mustCreate(t, kc, pc)
	startManager(t, passwordpolicy.Options{Resync: 5 * time.Second, Namespace: policyNS})

	cr := envPolicy(policyNS, "paused", 12)
	cr.Spec.ProviderConfigReference.Name = "paused"
	u, err := runtime.DefaultUnstructuredConverter.ToUnstructured(cr)
	if err != nil {
		t.Fatal(err)
	}
	// The typed client leaves an empty list out, and the CRD would default it.
	obj := &unstructured.Unstructured{Object: u}
	obj.SetGroupVersionKind(v1alpha1.PasswordPolicyGroupVersionKind)
	if err = unstructured.SetNestedSlice(obj.Object, []any{}, "spec", "managementPolicies"); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, kc, obj)
	if mp := get(t, kc, cr).Spec.ManagementPolicies; len(mp) != 0 {
		t.Fatalf("managementPolicies = %v as stored, want the empty list", mp)
	}

	eventually(t, "the PasswordPolicy to be marked paused or written", func() bool {
		return f.count("PUT") > 0 || condition(t, kc, cr, xpv2.TypeSynced).Reason == xpv2.ReasonReconcilePaused
	})
	time.Sleep(2 * time.Second)
	if n := f.count("PUT"); n != 0 {
		t.Errorf("Rauthy saw %d PUTs of a paused PasswordPolicy, want none", n)
	}
	if c := condition(t, kc, cr, xpv2.TypeSynced); c.Reason != xpv2.ReasonReconcilePaused {
		t.Errorf("Synced = %s %s, want reason %s", c.Status, c.Reason, xpv2.ReasonReconcilePaused)
	}
}

func envPolicy(namespace, name string, lengthMin int32) *v1alpha1.PasswordPolicy {
	cr := newPolicy(name, 0)
	cr.ObjectMeta = metav1.ObjectMeta{Namespace: namespace, Name: name}
	cr.Spec.ForProvider.LengthMin = lengthMin
	return cr
}

func startManager(t *testing.T, po passwordpolicy.Options) {
	t.Helper()
	skip := true
	mgr, err := ctrl.NewManager(envCfg, ctrl.Options{
		Scheme:                 scheme(t),
		Metrics:                metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress: "0",
		Controller:             config.Controller{SkipNameValidation: &skip},
		Client:                 kube.Options{Cache: &kube.CacheOptions{DisableFor: []kube.Object{&corev1.Secret{}}}},
	})
	if err != nil {
		t.Fatalf("build the manager: %v", err)
	}
	flags := &feature.Flags{}
	flags.Enable(feature.EnableBetaManagementPolicies)
	if err = passwordpolicy.SetupGated(mgr, controller.Options{
		Gate:                    openGate{},
		Logger:                  logging.NewNopLogger(),
		MaxConcurrentReconciles: 2,
		PollInterval:            time.Second,
		GlobalRateLimiter:       ratelimiter.NewGlobal(10),
		Features:                flags,
	}, po); err != nil {
		t.Fatalf("set up the controller: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if startErr := mgr.Start(ctx); startErr != nil {
			t.Errorf("manager stopped: %v", startErr)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
	if !mgr.GetCache().WaitForCacheSync(ctx) {
		t.Fatal("the manager's cache did not sync")
	}
	eventually(t, "the controller to start one worker", func() bool { return workers(t) == 1 })
}

// workers is the number of workers the PasswordPolicy controller started, as
// controller-runtime reports it; -1 before it reports.
func workers(t *testing.T) float64 {
	t.Helper()
	families, err := ctrlmetrics.Registry.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}
	name := managed.ControllerName(passwordpolicy.Kind().GroupKind())
	for _, f := range families {
		if f.GetName() != "controller_runtime_max_concurrent_reconciles" {
			continue
		}
		for _, m := range f.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == "controller" && l.GetValue() == name {
					return m.GetGauge().GetValue()
				}
			}
		}
	}
	return -1
}

// openGate is a gate whose CRDs are all present: it sets a controller up at
// once, as the provider's gate does once the CRD is established.
type openGate struct{}

func (openGate) Register(setup func(), _ ...schema.GroupVersionKind) { setup() }

func (openGate) Set(schema.GroupVersionKind, bool) bool { return true }

// get reads cr from the API server; nil once it is gone.
func get(t *testing.T, kc kube.Client, cr *v1alpha1.PasswordPolicy) *v1alpha1.PasswordPolicy {
	t.Helper()
	got := &v1alpha1.PasswordPolicy{}
	if err := kc.Get(t.Context(), kube.ObjectKeyFromObject(cr), got); err != nil {
		if kube.IgnoreNotFound(err) == nil {
			return nil
		}
		t.Fatalf("get the PasswordPolicy: %v", err)
	}
	return got
}

func condition(t *testing.T, kc kube.Client, cr *v1alpha1.PasswordPolicy, ct xpv2.ConditionType) xpv2.Condition {
	t.Helper()
	got := get(t, kc, cr)
	if got == nil {
		return xpv2.Condition{}
	}
	return got.GetCondition(ct)
}

// refused reports whether cr is not synced for the reason err.
func refused(t *testing.T, kc kube.Client, cr *v1alpha1.PasswordPolicy, err error) bool {
	t.Helper()
	c := condition(t, kc, cr, xpv2.TypeSynced)
	return c.Status == corev1.ConditionFalse && strings.Contains(c.Message, err.Error())
}

// poke changes an annotation so the controller reconciles cr now rather than
// after its error backoff.
func poke(t *testing.T, kc kube.Client, cr *v1alpha1.PasswordPolicy) {
	t.Helper()
	got := get(t, kc, cr)
	a := got.GetAnnotations()
	if a == nil {
		a = map[string]string{}
	}
	a["test/poke"] = time.Now().String()
	got.SetAnnotations(a)
	if err := kc.Update(t.Context(), got); err != nil {
		t.Fatalf("poke the PasswordPolicy: %v", err)
	}
}

// checkNotRewritten polls an up-to-date policy for 2s and checks that the
// write recorded at want is still the last one. A reconcile already running
// from a cache older than that write may PUT once more, but its status update
// conflicts and records nothing; a rewrite on polling would be recorded.
func checkNotRewritten(t *testing.T, kc kube.Client, p *v1alpha1.PasswordPolicy, want *metav1.Time) {
	t.Helper()
	time.Sleep(2 * time.Second)
	if at := get(t, kc, p).Status.AtProvider.AppliedAt; at == nil || !at.Equal(want) {
		t.Errorf("write recorded at %v while polling an up-to-date policy, want the one at %v", at, want)
	}
}

// eventually polls cond every 100ms for up to 30s.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
