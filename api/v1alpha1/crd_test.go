package v1alpha1

import (
	"os"
	"slices"
	"testing"

	"sigs.k8s.io/yaml"
)

// The fake client in the controller tests does not validate against the CRD
// schema, so a phase missing from the enum only shows up in a real cluster.
func TestRunPhasesAreInTheCRD(t *testing.T) {
	b, err := os.ReadFile("../../config/crd/bases/taskfleets.com_runs.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var crd struct {
		Spec struct {
			Versions []struct {
				Schema struct {
					OpenAPIV3Schema struct {
						Properties struct {
							Status struct {
								Properties struct {
									Phase struct {
										Enum []string `json:"enum"`
									} `json:"phase"`
								} `json:"properties"`
							} `json:"status"`
						} `json:"properties"`
					} `json:"openAPIV3Schema"`
				} `json:"schema"`
			} `json:"versions"`
		} `json:"spec"`
	}
	if err := yaml.Unmarshal(b, &crd); err != nil {
		t.Fatal(err)
	}
	enum := crd.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties.Status.Properties.Phase.Enum
	for _, p := range []RunPhase{RunPending, RunAwaitingApproval, RunRunning, RunSucceeded, RunFailed} {
		if !slices.Contains(enum, string(p)) {
			t.Errorf("phase %q is not in the CRD enum %v; fix the +kubebuilder:validation:Enum marker and run make manifests", p, enum)
		}
	}
}
