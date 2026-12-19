package passwordpolicy_test

import (
	"reflect"
	"slices"
	"testing"

	rauthy "github.com/fluencelabs/rauthy-go"

	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
)

// TestDifferencesCoverEveryField: changing any one field of the request,
// found by reflection, is reported as exactly that field, so a field added to
// rauthy.PasswordPolicy cannot go uncompared.
func TestDifferencesCoverEveryField(t *testing.T) {
	t.Parallel()
	base := filledPolicy(t)
	if d := passwordpolicy.Differences(base, base); len(d) != 0 {
		t.Fatalf("Differences(p, p) = %v, want none", d)
	}
	var seen []string
	n := reflect.TypeFor[rauthy.PasswordPolicy]().NumField()
	for i := range n {
		field := reflect.TypeFor[rauthy.PasswordPolicy]().Field(i).Name
		for how, perturb := range perturbations(reflect.ValueOf(base).Field(i).Kind()) {
			got := clonePolicy(base)
			perturb(reflect.ValueOf(&got).Elem().Field(i))
			d := passwordpolicy.Differences(base, got)
			if len(d) != 1 {
				t.Errorf("%s %s: Differences = %v, want exactly one field", field, how, d)
				continue
			}
			if how != "changed" {
				continue
			}
			if slices.Contains(seen, d[0]) {
				t.Errorf("%s: reported as %q, which another field also is", field, d[0])
			}
			seen = append(seen, d[0])
		}
	}
}

// filledPolicy sets every field of a policy to a distinct value.
func filledPolicy(t *testing.T) rauthy.PasswordPolicy {
	t.Helper()
	var p rauthy.PasswordPolicy
	v := reflect.ValueOf(&p).Elem()
	for i := range v.NumField() {
		f := v.Field(i)
		switch f.Kind() { //nolint:exhaustive // Any other kind fails the test.
		case reflect.Int32:
			f.SetInt(int64(i + 1))
		case reflect.Pointer:
			f.Set(reflect.ValueOf(new(int32(i + 1))))
		default:
			t.Fatalf("field %s has kind %s, which the test cannot perturb", v.Type().Field(i).Name, f.Kind())
		}
	}
	return p
}

// clonePolicy copies p with fresh pointees, so changing the copy leaves p
// alone.
func clonePolicy(p rauthy.PasswordPolicy) rauthy.PasswordPolicy {
	v := reflect.ValueOf(&p).Elem()
	for _, f := range v.Fields() {
		if f.Kind() == reflect.Pointer && !f.IsNil() {
			f.Set(reflect.ValueOf(new(int32(f.Elem().Int()))))
		}
	}
	return p
}

// perturbations are the ways a field of the given kind can change: any field
// can change its value, and an optional one can also be unset.
func perturbations(k reflect.Kind) map[string]func(reflect.Value) {
	if k != reflect.Pointer {
		return map[string]func(reflect.Value){"changed": func(f reflect.Value) { f.SetInt(f.Int() + 100) }}
	}
	return map[string]func(reflect.Value){
		"changed": func(f reflect.Value) { f.Set(reflect.ValueOf(new(int32(f.Elem().Int() + 100)))) },
		"unset":   func(f reflect.Value) { f.Set(reflect.Zero(f.Type())) },
	}
}
