package executor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
)

// ContainerName is the container that runs the script or command.
const ContainerName = "run"

// Finished jobs, and their pods with the logs, are removed after a day.
const jobTTLSeconds = int32(24 * 60 * 60)

// JobExecutor runs each Run as a Kubernetes Job.
type JobExecutor struct {
	Client      client.Client
	Scheme      *runtime.Scheme
	RunnerImage string
}

// JobName is the Job of a run. Job names become pod labels, which allow 63
// characters, and the Job controller adds a suffix to pod names, so long run
// names are cut and made unique with a hash.
func JobName(runName string) string {
	const limit = 52
	if len(runName) <= limit {
		return runName
	}
	sum := sha256.Sum256([]byte(runName))
	return runName[:limit-9] + "-" + hex.EncodeToString(sum[:])[:8]
}

// BuildJob describes the Job that runs a run. It has no side effects, so the
// shape of the Job can be tested without a cluster.
func BuildJob(run *tfv1.Run, runbook *tfv1.Runbook, env []corev1.EnvVar, runnerImage string) *batchv1.Job {
	spec := runbook.Spec
	image := spec.Image
	if image == "" {
		image = runnerImage
	}
	command := spec.Command
	if spec.Script != nil {
		command = []string{"sh", "-ec", *spec.Script}
	}

	labels := map[string]string{
		LabelManagedBy: ManagedBy,
		LabelRun:       run.Name,
		LabelRunbook:   runbook.Name,
	}
	allEnv := append([]corev1.EnvVar{
		{Name: "TF_RUN", Value: run.Name},
		{Name: "TF_RUNBOOK", Value: runbook.Name},
	}, env...)

	timeout := spec.TimeoutSeconds
	if timeout <= 0 {
		timeout = 600
	}

	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      JobName(run.Name),
			Namespace: run.Namespace,
			Labels:    labels,
		},
		Spec: batchv1.JobSpec{
			BackoffLimit:            new(int32(0)),
			ActiveDeadlineSeconds:   new(timeout),
			TTLSecondsAfterFinished: new(jobTTLSeconds),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					RestartPolicy:      corev1.RestartPolicyNever,
					ServiceAccountName: spec.ServiceAccountName,
					// without an account of its own, the run gets no API access
					AutomountServiceAccountToken: new(spec.ServiceAccountName != ""),
					Containers: []corev1.Container{{
						Name:    ContainerName,
						Image:   image,
						Command: command,
						Env:     allEnv,
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("10m"),
								corev1.ResourceMemory: resource.MustParse("32Mi"),
							},
						},
						SecurityContext: &corev1.SecurityContext{
							AllowPrivilegeEscalation: new(false),
							Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
							SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
						},
					}},
				},
			},
		},
	}
}

// Start creates the run's Job, owned by the Run so it goes away with it.
func (e *JobExecutor) Start(ctx context.Context, run *tfv1.Run, runbook *tfv1.Runbook, env []corev1.EnvVar) (string, error) {
	job := BuildJob(run, runbook, env, e.RunnerImage)
	if err := controllerutil.SetControllerReference(run, job, e.Scheme); err != nil {
		return "", err
	}
	if err := e.Client.Create(ctx, job); err != nil && !apierrors.IsAlreadyExists(err) {
		return "", fmt.Errorf("creating job: %w", err)
	}
	return job.Name, nil
}

// Observe reads the Job and its pod.
// Cancel deletes the run's Job; its pod gets the usual grace period to stop.
func (e *JobExecutor) Cancel(ctx context.Context, run *tfv1.Run) error {
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: JobName(run.Name), Namespace: run.Namespace}}
	err := e.Client.Delete(ctx, job, client.PropagationPolicy(metav1.DeletePropagationBackground))
	return client.IgnoreNotFound(err)
}

func (e *JobExecutor) Observe(ctx context.Context, run *tfv1.Run) (Observation, error) {
	var job batchv1.Job
	key := client.ObjectKey{Namespace: run.Namespace, Name: run.Status.JobName}
	if err := e.Client.Get(ctx, key, &job); err != nil {
		if apierrors.IsNotFound(err) {
			return Observation{
				Phase:   tfv1.RunFailed,
				Reason:  tfv1.ReasonPodFailed,
				Message: "the job of this run no longer exists",
			}, nil
		}
		return Observation{}, err
	}

	pod, err := e.latestPod(ctx, &job)
	if err != nil {
		return Observation{}, err
	}
	obs := Observation{Phase: tfv1.RunPending, Message: "waiting for the pod to start"}
	if pod != nil {
		obs.PodName = pod.Name
		obs.StartTime = pod.Status.StartTime
		obs.ExitCode = exitCode(pod)
		if pod.Status.Phase == corev1.PodRunning {
			obs.Phase = tfv1.RunRunning
			obs.Message = "running"
		}
	}

	for _, c := range job.Status.Conditions {
		if c.Status != corev1.ConditionTrue {
			continue
		}
		switch c.Type {
		case batchv1.JobComplete:
			obs.Phase = tfv1.RunSucceeded
			obs.Message = "finished successfully"
			obs.CompletionTime = completion(&job, c)
		case batchv1.JobFailed:
			obs.Phase = tfv1.RunFailed
			obs.CompletionTime = completion(&job, c)
			switch {
			case c.Reason == batchv1.JobReasonDeadlineExceeded:
				obs.Reason = tfv1.ReasonTimeout
				obs.Message = "stopped after the runbook's timeout"
			case obs.ExitCode != nil:
				obs.Reason = tfv1.ReasonExitCode
				obs.Message = fmt.Sprintf("exited with code %d", *obs.ExitCode)
			default:
				obs.Reason = tfv1.ReasonPodFailed
				obs.Message = c.Message
			}
		}
	}
	return obs, nil
}

func (e *JobExecutor) latestPod(ctx context.Context, job *batchv1.Job) (*corev1.Pod, error) {
	var pods corev1.PodList
	if err := e.Client.List(ctx, &pods,
		client.InNamespace(job.Namespace),
		client.MatchingLabels{batchv1.JobNameLabel: job.Name},
	); err != nil {
		return nil, err
	}
	var latest *corev1.Pod
	for i := range pods.Items {
		p := &pods.Items[i]
		if latest == nil || p.CreationTimestamp.After(latest.CreationTimestamp.Time) {
			latest = p
		}
	}
	return latest, nil
}

func exitCode(pod *corev1.Pod) *int32 {
	for _, s := range pod.Status.ContainerStatuses {
		if s.Name == ContainerName && s.State.Terminated != nil {
			return new(s.State.Terminated.ExitCode)
		}
	}
	return nil
}

func completion(job *batchv1.Job, c batchv1.JobCondition) *metav1.Time {
	if job.Status.CompletionTime != nil {
		return job.Status.CompletionTime
	}
	t := c.LastTransitionTime
	return &t
}
