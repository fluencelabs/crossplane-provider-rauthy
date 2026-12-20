package v1alpha1_test

import (
	"maps"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/fluencelabs/crossplane-provider-rauthy/internal/crdadmit"
)

// admit validates a Client spec.forProvider against the generated CRD schema
// the way the API server does on create, CEL rules included, and returns the
// errors.
func admit(t *testing.T, forProvider map[string]any) field.ErrorList {
	t.Helper()
	return admitObject(t, forProviderObject(forProvider), nil)
}

func admitObject(t *testing.T, obj, old map[string]any) field.ErrorList {
	t.Helper()
	return admitAgainst(t, clientSchema(t), obj, old)
}

// admitAgainst validates obj against the CRD schema s the way the API server
// does: on create when old is nil, as an update of old otherwise.
func admitAgainst(t *testing.T, s *apiextensionsv1.JSONSchemaProps, obj, old map[string]any) field.ErrorList {
	t.Helper()
	return crdadmit.Validate(t, s, obj, old)
}

func forProviderObject(fp map[string]any) map[string]any {
	return map[string]any{
		"apiVersion": "rauthy.fluence.dev/v1alpha1",
		"kind":       "Client",
		"metadata":   map[string]any{"name": "app", "namespace": "apps"},
		"spec":       map[string]any{"forProvider": fp},
	}
}

func minimalForProvider(extra map[string]any) map[string]any {
	fp := map[string]any{
		"confidential": true,
		"redirectUris": []any{"https://app.example.com/callback"},
	}
	maps.Copy(fp, extra)
	return fp
}

// Rauthy replaces an empty scope list with its default and refuses an empty
// flow list, so none of these may be submitted empty; a non-empty value and
// leaving the field out are both admitted.
func TestCRDRejectsEmptyRequiredLists(t *testing.T) {
	t.Parallel()
	if errs := admit(t, minimalForProvider(nil)); len(errs) != 0 {
		t.Fatalf("a minimal spec is rejected: %v", errs)
	}
	nonEmpty := map[string]any{
		"scopes":        []any{"openid"},
		"defaultScopes": []any{"openid"},
		"flowsEnabled":  []any{"authorization_code"},
	}
	for field, value := range nonEmpty {
		if errs := admit(t, minimalForProvider(map[string]any{field: value})); len(errs) != 0 {
			t.Errorf("%s: %v is rejected: %v", field, value, errs)
		}
		if errs := admit(t, minimalForProvider(map[string]any{field: []any{}})); len(errs) == 0 {
			t.Errorf("%s: [] is admitted, want it rejected", field)
		}
	}
}

// A public client has no secret, so PKCE with S256 is what protects its
// authorization codes: when its challenge methods are set they must include
// S256. Leaving them unset keeps what Rauthy holds and stays allowed; a
// confidential client may set any list.
func TestCRDPublicClientKeepsS256(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		extra      map[string]any
		wantErrors bool
	}{
		{"public []", map[string]any{"confidential": false, "challenges": []any{}}, true},
		{"public [plain]", map[string]any{"confidential": false, "challenges": []any{"plain"}}, true},
		{"public [S256]", map[string]any{"confidential": false, "challenges": []any{"S256"}}, false},
		{"public [S256, plain]", map[string]any{"confidential": false, "challenges": []any{"S256", "plain"}}, false},
		{"public null", map[string]any{"confidential": false, "challenges": nil}, false},
		{"public unset", map[string]any{"confidential": false}, false},
		{"confidential []", map[string]any{"confidential": true, "challenges": []any{}}, false},
	}
	for _, c := range cases {
		errs := admit(t, minimalForProvider(c.extra))
		if got := len(errs) != 0; got != c.wantErrors {
			t.Errorf("%s: errors %v, want rejected=%t", c.name, errs, c.wantErrors)
		}
	}
}

func TestCRDPublicClientLegacyRatcheting(t *testing.T) {
	t.Parallel()
	for name, methods := range map[string][]any{"empty": {}, "plain": {"plain"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			old := forProviderObject(minimalForProvider(map[string]any{"confidential": false, "challenges": methods}))
			cases := []struct {
				name       string
				edit       func(map[string]any)
				wantErrors bool
			}{
				{"metadata", func(obj map[string]any) {
					obj["metadata"].(map[string]any)["labels"] = map[string]any{"edited": "true"}
				}, false},
				{"finalizer", func(obj map[string]any) {
					obj["metadata"].(map[string]any)["finalizers"] = []any{"finalizer.managedresource.crossplane.io"}
				}, false},
				{
					"status",
					func(obj map[string]any) { obj["status"] = map[string]any{"atProvider": map[string]any{"id": "app"}} },
					false,
				},
				{"unrelated forProvider", func(obj map[string]any) {
					obj["spec"].(map[string]any)["forProvider"].(map[string]any)["name"] = "edited"
				}, true},
				{"repaired forProvider", func(obj map[string]any) {
					fp := obj["spec"].(map[string]any)["forProvider"].(map[string]any)
					fp["name"] = "edited"
					fp["challenges"] = []any{"S256"}
				}, false},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					obj := runtime.DeepCopyJSON(old)
					tc.edit(obj)
					if errs := admitObject(t, obj, old); (len(errs) != 0) != tc.wantErrors {
						t.Errorf("errors %v, want rejected=%t", errs, tc.wantErrors)
					}
				})
			}
		})
	}
}

func TestCRDRejectsEmptyOwnershipClientID(t *testing.T) {
	for _, id := range []string{"", "app"} {
		obj := forProviderObject(minimalForProvider(nil))
		obj["status"] = map[string]any{"ownership": map[string]any{
			"backend": "synthetic-backend", "clientID": id, "createdAt": "2026-11-17T00:00:00Z",
		}}
		errs := admitObject(t, obj, nil)
		if (len(errs) != 0) != (id == "") {
			t.Errorf("clientID %q: %v", id, errs)
		}
	}
}

// admitPasswordPolicy validates a PasswordPolicy with spec.forProvider fp
// against its generated CRD schema on create.
func admitPasswordPolicy(t *testing.T, fp map[string]any) field.ErrorList {
	t.Helper()
	spec := map[string]any{}
	if fp != nil {
		spec["forProvider"] = fp
	}
	return admitPasswordPolicySpec(t, spec)
}

// admitPasswordPolicySpec validates a PasswordPolicy with the given spec
// against its generated CRD schema on create.
func admitPasswordPolicySpec(t *testing.T, spec map[string]any) field.ErrorList {
	t.Helper()
	obj := map[string]any{
		"apiVersion": "rauthy.fluence.dev/v1alpha1",
		"kind":       "PasswordPolicy",
		"metadata":   map[string]any{"name": "rauthy", "namespace": "rauthy"},
		"spec":       spec,
	}
	return admitAgainst(t, crdSchema(t, "rauthy.fluence.dev_passwordpolicies.yaml"), obj, nil)
}

func passwordPolicy(extra map[string]any) map[string]any {
	fp := map[string]any{"lengthMin": int64(8), "lengthMax": int64(128)}
	maps.Copy(fp, extra)
	return fp
}

// The bounds are the ones Rauthy enforces; both edges of every range are
// admitted and the values just outside are refused.
func TestCRDPasswordPolicyBounds(t *testing.T) {
	t.Parallel()
	ranges := map[string][2]int64{
		"lengthMin":        {8, 128},
		"lengthMax":        {8, 128},
		"includeLowerCase": {1, 32},
		"includeUpperCase": {1, 32},
		"includeDigits":    {1, 32},
		"includeSpecial":   {1, 32},
		"validDays":        {1, 3650},
		"notRecentlyUsed":  {1, 10},
	}
	for name, r := range ranges {
		for _, c := range []struct {
			value      int64
			wantErrors bool
		}{{r[0] - 1, true}, {r[0], false}, {r[1], false}, {r[1] + 1, true}} {
			extra := map[string]any{name: c.value}
			// Keep the other length out of the way of the cross-field rule.
			switch name {
			case "lengthMin":
				extra["lengthMax"] = int64(128)
			case "lengthMax":
				extra["lengthMin"] = int64(8)
			}
			errs := admitPasswordPolicy(t, passwordPolicy(extra))
			if got := len(errs) != 0; got != c.wantErrors {
				t.Errorf("%s=%d: errors %v, want rejected=%t", name, c.value, errs, c.wantErrors)
			}
		}
	}
}

// Rauthy accepts a policy no password can satisfy and then refuses every
// password, so the CRD refuses a minimum above the maximum and required
// characters that do not fit into the maximum length.
func TestCRDPasswordPolicyIsSatisfiable(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		fp         map[string]any
		wantErrors bool
	}{
		{"min == max", map[string]any{"lengthMin": int64(20), "lengthMax": int64(20)}, false},
		{"min > max", map[string]any{"lengthMin": int64(21), "lengthMax": int64(20)}, true},
		{"all required fill max", map[string]any{
			"lengthMin": int64(8), "lengthMax": int64(10),
			"includeLowerCase": int64(3), "includeUpperCase": int64(3),
			"includeDigits": int64(2), "includeSpecial": int64(2),
		}, false},
		{"all required exceed max", map[string]any{
			"lengthMin": int64(8), "lengthMax": int64(10),
			"includeLowerCase": int64(3), "includeUpperCase": int64(3),
			"includeDigits": int64(3), "includeSpecial": int64(2),
		}, true},
		{"some required fill max", map[string]any{
			"lengthMin": int64(8), "lengthMax": int64(10),
			"includeLowerCase": int64(5), "includeDigits": int64(5),
		}, false},
		{"some required exceed max", map[string]any{
			"lengthMin": int64(8), "lengthMax": int64(10),
			"includeLowerCase": int64(6), "includeDigits": int64(5),
		}, true},
		{"one required exceeds max", map[string]any{
			"lengthMin": int64(8), "lengthMax": int64(10), "includeSpecial": int64(11),
		}, true},
		{"none required", map[string]any{"lengthMin": int64(8), "lengthMax": int64(8)}, false},
	}
	for _, c := range cases {
		errs := admitPasswordPolicy(t, c.fp)
		if got := len(errs) != 0; got != c.wantErrors {
			t.Errorf("%s: errors %v, want rejected=%t", c.name, errs, c.wantErrors)
		}
	}
}

// The PUT replaces the whole policy, so the lengths cannot be left out.
func TestCRDPasswordPolicyRequiresLengths(t *testing.T) {
	t.Parallel()
	cases := map[string]map[string]any{
		"no forProvider": nil,
		"no lengthMin":   {"lengthMax": int64(128)},
		"no lengthMax":   {"lengthMin": int64(8)},
	}
	for name, fp := range cases {
		if errs := admitPasswordPolicy(t, fp); len(errs) == 0 {
			t.Errorf("%s: admitted, want rejected", name)
		}
	}
	if errs := admitPasswordPolicy(t, passwordPolicy(nil)); len(errs) != 0 {
		t.Errorf("the minimal policy is rejected: %v", errs)
	}
}

// A PasswordPolicy has no connection details, so a connection secret is
// refused rather than left empty.
func TestCRDPasswordPolicyRefusesConnectionSecret(t *testing.T) {
	t.Parallel()
	spec := map[string]any{
		"forProvider":                passwordPolicy(nil),
		"writeConnectionSecretToRef": map[string]any{"name": "policy"},
	}
	if errs := admitPasswordPolicySpec(t, spec); len(errs) == 0 {
		t.Error("writeConnectionSecretToRef admitted, want rejected")
	}
}

// Leaving managementPolicies out admits the resource: it defaults to [*].
// Which sets are admitted is pinned against the controller by
// TestManagementPoliciesMatchTheCRD in internal/controller/passwordpolicy.
func TestCRDPasswordPolicyDefaultPolicies(t *testing.T) {
	t.Parallel()
	if errs := admitPasswordPolicySpec(t, map[string]any{"forProvider": passwordPolicy(nil)}); len(errs) != 0 {
		t.Errorf("no managementPolicies: rejected %v", errs)
	}
}

// This provider has no namespaced ProviderConfig, so a PasswordPolicy may
// only name a ClusterProviderConfig or leave the reference to its default.
func TestCRDPasswordPolicyRequiresClusterProviderConfig(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		ref        map[string]any
		wantErrors bool
	}{
		{"cluster provider config", map[string]any{"kind": "ClusterProviderConfig", "name": "password-policy"}, false},
		{"provider config", map[string]any{"kind": "ProviderConfig", "name": "password-policy"}, true},
		{"omitted", nil, false},
	}
	for _, c := range cases {
		spec := map[string]any{"forProvider": passwordPolicy(nil)}
		if c.ref != nil {
			spec["providerConfigRef"] = c.ref
		}
		errs := admitPasswordPolicySpec(t, spec)
		if got := len(errs) != 0; got != c.wantErrors {
			t.Errorf("%s: errors %v, want rejected=%t", c.name, errs, c.wantErrors)
		}
	}
}
