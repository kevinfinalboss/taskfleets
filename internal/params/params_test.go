package params

import (
	"strings"
	"testing"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
)

var declared = []tfv1.Param{
	{Name: "service", Type: tfv1.ParamString, Required: true, Pattern: `^[a-z-]+$`},
	{Name: "replicas", Type: tfv1.ParamNumber, Default: "1"},
	{Name: "dry-run", Type: tfv1.ParamBoolean, Default: "true"},
	{Name: "env", Type: tfv1.ParamChoice, Choices: []string{"dev", "prod"}},
}

func TestResolveFillsDefaults(t *testing.T) {
	got, err := Resolve(declared, map[string]string{"service": "jellyfin"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := map[string]string{"service": "jellyfin", "replicas": "1", "dry-run": "true"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestResolveReportsEveryProblem(t *testing.T) {
	_, err := Resolve(declared, map[string]string{
		"replicas": "lots",
		"dry-run":  "maybe",
		"env":      "staging",
		"extra":    "x",
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{
		"service is required",
		`replicas: "lots" is not a number`,
		`dry-run: "maybe" must be true or false`,
		`env: "staging" is not one of dev, prod`,
		"extra is not a parameter of this runbook",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestResolveChecksPattern(t *testing.T) {
	_, err := Resolve(declared, map[string]string{"service": "Jelly Fin"})
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("expected a pattern error, got %v", err)
	}
}

func TestResolveInvalidPatternIsTheRunbooksFault(t *testing.T) {
	bad := []tfv1.Param{{Name: "x", Pattern: "("}}
	_, err := Resolve(bad, map[string]string{"x": "a"})
	if err == nil || !strings.Contains(err.Error(), "the runbook's pattern") {
		t.Fatalf("expected an invalid pattern error, got %v", err)
	}
}

func TestEmptyValueFallsBackToDefault(t *testing.T) {
	got, err := Resolve(declared, map[string]string{"service": "a", "replicas": ""})
	if err != nil {
		t.Fatal(err)
	}
	if got["replicas"] != "1" {
		t.Errorf("replicas = %q, want the default 1", got["replicas"])
	}
}

func TestEnvNamesAndOrder(t *testing.T) {
	env := Env(map[string]string{"dry-run": "true", "service": "jellyfin"})
	if len(env) != 2 || env[0].Name != "TF_PARAM_DRY_RUN" || env[1].Name != "TF_PARAM_SERVICE" {
		t.Fatalf("unexpected env: %+v", env)
	}
}
