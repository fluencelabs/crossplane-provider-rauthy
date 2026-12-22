// Package crdadmit validates objects against a generated CRD schema the way
// the API server admits them, CEL rules included. It is a test helper: only
// tests import it, and it reports its own failures through testing.TB.
package crdadmit

import (
	"context"
	"os"
	"testing"

	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel/model"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/defaulting"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
	"k8s.io/apiserver/pkg/cel/common"
	"sigs.k8s.io/yaml"
)

// Schema returns the OpenAPI schema of the only version of the CRD in the
// file at path.
func Schema(t testing.TB, path string) *apiextensionsv1.JSONSchemaProps {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the CRD %s: %v", path, err)
	}
	var crd apiextensionsv1.CustomResourceDefinition
	if err = yaml.Unmarshal(raw, &crd); err != nil {
		t.Fatalf("parse the CRD %s: %v", path, err)
	}
	if len(crd.Spec.Versions) != 1 {
		t.Fatalf("the CRD %s has %d versions, want 1", path, len(crd.Spec.Versions))
	}
	return crd.Spec.Versions[0].Schema.OpenAPIV3Schema
}

// Validate validates obj against the CRD schema s the way the API server
// does: on create when old is nil, as an update of old otherwise.
func Validate(t testing.TB, s *apiextensionsv1.JSONSchemaProps, obj, old map[string]any) field.ErrorList {
	t.Helper()
	var internal apiextensions.JSONSchemaProps
	if err := apiextensionsv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(
		s, &internal, nil); err != nil {
		t.Fatalf("convert the schema: %v", err)
	}
	v, _, err := validation.NewSchemaValidator(&internal)
	if err != nil {
		t.Fatalf("build the schema validator: %v", err)
	}
	structural, err := schema.NewStructural(&internal)
	if err != nil {
		t.Fatalf("build the structural schema: %v", err)
	}
	// The API server prunes non-nullable nulls before schema and CEL validation.
	defaulting.PruneNonNullableNullsWithoutDefaults(obj, structural)
	var errs field.ErrorList
	var opts []cel.Option
	if old == nil {
		errs = validation.ValidateCustomResource(nil, obj, v)
	} else {
		correlation := common.NewCorrelatedObject(obj, old, &model.Structural{Structural: structural})
		errs = validation.ValidateCustomResourceUpdate(nil, obj, old, v, validation.WithRatcheting(correlation))
		opts = append(opts, cel.WithRatcheting(correlation))
	}
	if rules := cel.NewValidator(structural, true, celconfig.PerCallLimit); rules != nil {
		celErrs, _ := rules.Validate(
			context.Background(), nil, structural, obj, old, celconfig.RuntimeCELCostBudget, opts...,
		)
		errs = append(errs, celErrs...)
	}
	return errs
}
