//go:build envtest

package passwordpolicy_test

import (
	"net/http"
	"testing"
	"time"

	xpv2 "github.com/crossplane/crossplane/apis/v2/core/v2"
	corev1 "k8s.io/api/core/v1"
	kube "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
)

// TestEnvUnconfirmedWriteIsRetried: Rauthy answers the PUT with a 5xx, or
// with a 200 and no body, so the write is not confirmed. The reconciler
// persists it as unconfirmed, the backend and the write time with no hash,
// and a later reconcile writes again; once Rauthy answers with the policy,
// the write is confirmed.
func TestEnvUnconfirmedWriteIsRetried(t *testing.T) {
	for id, fail := range map[string]func(f *fakeRauthy){
		"5xx":       func(f *fakeRauthy) { f.failPut = http.StatusBadGateway },
		"empty-200": func(f *fakeRauthy) { f.emptyPut = http.StatusOK },
	} {
		t.Run(id, func(t *testing.T) { checkEnvUnconfirmedWrite(t, "unconfirmed-"+id, fail) })
	}
}

func checkEnvUnconfirmedWrite(t *testing.T, id string, fail func(f *fakeRauthy)) {
	t.Helper()
	kc, err := kube.New(envCfg, kube.Options{Scheme: scheme(t)})
	if err != nil {
		t.Fatal(err)
	}
	f := newFakeRauthy(t)
	f.mu.Lock()
	fail(f)
	f.mu.Unlock()
	providerNS, policyNS := id+"-system", id
	for _, ns := range []string{providerNS, policyNS} {
		mustCreate(t, kc, &corev1.Namespace{Name: ns})
	}
	secret := apiKeySecret()
	secret.Namespace = providerNS
	mustCreate(t, kc, secret)
	pc := providerConfig(id, f.srv.URL)
	pc.Spec.Credentials.SecretRef.Namespace = providerNS
	mustCreate(t, kc, pc)
	startManager(t, passwordpolicy.Options{Resync: time.Hour, Namespace: policyNS})

	cr := envPolicy(policyNS, "policy", 12)
	cr.Spec.ProviderConfigReference.Name = id
	mustCreate(t, kc, cr)
	var got *v1alpha1.PasswordPolicy
	eventually(t, "the unconfirmed write to be persisted", func() bool {
		got = get(t, kc, cr)
		return got.Status.AtProvider.AppliedAt != nil
	})
	at := got.Status.AtProvider
	if b := backendOf(t, f.srv.URL); got.Status.Backend != b {
		t.Errorf("backend = %q, want %q", got.Status.Backend, b)
	}
	if at.AppliedHash != "" || at.AppliedGeneration != 0 || at.Policy != nil {
		t.Errorf("atProvider = %+v, want only the write time of an unconfirmed write", at)
	}

	puts := f.count(http.MethodPut)
	eventually(t, "a later reconcile to write again", func() bool { return f.count(http.MethodPut) > puts })
	f.mu.Lock()
	f.failPut, f.emptyPut = 0, 0
	f.mu.Unlock()
	eventually(t, "the write to be confirmed", func() bool {
		return get(t, kc, cr).Status.AtProvider.AppliedHash != "" &&
			condition(t, kc, cr, xpv2.TypeReady).Status == corev1.ConditionTrue
	})
}
