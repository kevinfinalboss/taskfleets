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
	LabelStep      = "taskfleets.com/step"
	ManagedBy      = "taskfleets"
)

// Step is one container run, resolved by the controller: the runbook's
// script or command, or one of its steps.
type Step struct {
	// Name of the step; "main" for runbooks without steps.
	Name string
	// JobName runs the step.
	JobName            string
	Runbook            string
	Image              string
	Command            []string
	ServiceAccountName string
	TimeoutSeconds     int64
	Retries            int32
	Env                []corev1.EnvVar
	// Mask names the variables whose values are hidden in the logs.
	Mask []string
}

// Observation is the state of a step as the executor sees it.
type Observation struct {
	Phase          tfv1.RunPhase
	Reason         string
	Message        string
	PodName        string
	ExitCode       *int32
	Attempts       int32
	StartTime      *metav1.Time
	CompletionTime *metav1.Time
	// Outputs the step wrote to $TF_OUTPUTS, once it ended.
	Outputs map[string]string
	// OutputsNote explains outputs that were left out.
	OutputsNote string
}

// Executor starts steps and observes them.
type Executor interface {
	// Start begins the step. Calling it again for the same step must not
	// start a second execution.
	Start(ctx context.Context, run *tfv1.Run, step Step) error

	// Observe reports the current state of a started step.
	Observe(ctx context.Context, run *tfv1.Run, jobName string) (Observation, error)

	// Cancel stops the step. Stopping a step that already ended is not an
	// error.
	Cancel(ctx context.Context, run *tfv1.Run, jobName string) error
}
