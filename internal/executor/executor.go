// Package executor runs a Run and reports how it is going. The controller only
// talks to the Executor interface, so the same reconcile logic drives real
// Kubernetes Jobs and the simulated runs of demo mode.
package executor

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
)

// Labels set on everything taskfleets creates for a run.
const (
	LabelManagedBy = "app.kubernetes.io/managed-by"
	LabelRun       = "taskfleets.com/run"
	LabelRunbook   = "taskfleets.com/runbook"
	ManagedBy      = "taskfleets"
)

// Observation is the state of a run as the executor sees it.
type Observation struct {
	Phase          tfv1.RunPhase
	Reason         string
	Message        string
	PodName        string
	ExitCode       *int32
	StartTime      *metav1.Time
	CompletionTime *metav1.Time
}

// Executor starts runs and observes them.
type Executor interface {
	// Start begins the run and returns the name of what runs it. Calling it
	// again for the same run must not start a second execution.
	Start(ctx context.Context, run *tfv1.Run, runbook *tfv1.Runbook, env []corev1.EnvVar) (string, error)

	// Observe reports the current state of a started run.
	Observe(ctx context.Context, run *tfv1.Run) (Observation, error)
	// Cancel stops the run. Stopping a run that already ended is not an error.
	Cancel(ctx context.Context, run *tfv1.Run) error
}
