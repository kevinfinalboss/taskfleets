package executor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/runner"
)

// ContainerName is the container that runs the script or command.
const ContainerName = "run"

// Finished jobs, and their pods with the logs, are removed after a day.
const jobTTLSeconds = int32(24 * 60 * 60)

// JobExecutor runs each step as a Kubernetes Job.
type JobExecutor struct {
	Client      client.Client
	Scheme      *runtime.Scheme
	RunnerImage string
	// ToolsImage holds the taskfleets binary, which an init container copies
	// into each step's pod to hide secrets and collect outputs. Without it,
	// steps run as they are, with neither.
	ToolsImage string
}

// Where the tools live in a step's pod.
const (
	toolsVolume = "taskfleets"
	toolsDir    = "/tf"
	toolsBinary = toolsDir + "/bin/taskfleets"
	outputsFile = toolsDir + "/outputs"
)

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

// StepJobName is the Job of one step of a run with several.
func StepJobName(runName, step string) string {
	return JobName(runName + "-" + step)
}

// BuildJob describes the Job that runs a step. It has no side effects, so
// the shape of the Job can be tested without a cluster.
func BuildJob(run *tfv1.Run, step Step, runnerImage, toolsImage string) *batchv1.Job {
	image := step.Image
	if image == "" {
		image = runnerImage
	}
	labels := map[string]string{
		LabelManagedBy: ManagedBy,
		LabelRun:       run.Name,
		LabelRunbook:   step.Runbook,
		LabelStep:      step.Name,
	}
	env := append([]corev1.EnvVar{
		{Name: "TF_RUN", Value: run.Name},
		{Name: "TF_RUNBOOK", Value: step.Runbook},
		{Name: "TF_STEP", Value: step.Name},
	}, step.Env...)

	timeout := step.TimeoutSeconds
	if timeout <= 0 {
		timeout = 600
	}
	securityContext := &corev1.SecurityContext{
		AllowPrivilegeEscalation: new(false),
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
	}
	container := corev1.Container{
		Name:    ContainerName,
		Image:   image,
		Command: step.Command,
		Env:     env,
		Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("10m"),
				corev1.ResourceMemory: resource.MustParse("32Mi"),
			},
		},
		SecurityContext: securityContext,
	}
	pod := corev1.PodSpec{
		RestartPolicy:      corev1.RestartPolicyNever,
		ServiceAccountName: step.ServiceAccountName,
		// without an account of its own, the run gets no API access
		AutomountServiceAccountToken: new(step.ServiceAccountName != ""),
	}
	if toolsImage != "" {
		container.Command = append([]string{toolsBinary, "exec", "--"}, step.Command...)
		container.Env = append(container.Env,
			corev1.EnvVar{Name: runner.EnvOutputs, Value: outputsFile},
			corev1.EnvVar{Name: runner.EnvMask, Value: strings.Join(step.Mask, ",")},
		)
		container.VolumeMounts = []corev1.VolumeMount{{Name: toolsVolume, MountPath: toolsDir}}
		pod.Volumes = []corev1.Volume{{
			Name:         toolsVolume,
			VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: new(resource.MustParse("200Mi"))}},
		}}
		pod.InitContainers = []corev1.Container{{
			Name:         "taskfleets-tools",
			Image:        toolsImage,
			Command:      []string{"/taskfleets", "install-tools", toolsDir + "/bin"},
			VolumeMounts: []corev1.VolumeMount{{Name: toolsVolume, MountPath: toolsDir}},
			Resources: corev1.ResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("10m"),
					corev1.ResourceMemory: resource.MustParse("16Mi"),
				},
			},
			SecurityContext: securityContext,
		}}
	}
	pod.Containers = []corev1.Container{container}

	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      step.JobName,
			Namespace: run.Namespace,
			Labels:    labels,
		},
		Spec: batchv1.JobSpec{
			BackoffLimit:            new(step.Retries),
			ActiveDeadlineSeconds:   new(timeout),
			TTLSecondsAfterFinished: new(jobTTLSeconds),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec:       pod,
			},
		},
	}
}

// Start creates the step's Job, owned by the Run so it goes away with it.
func (e *JobExecutor) Start(ctx context.Context, run *tfv1.Run, step Step) error {
	job := BuildJob(run, step, e.RunnerImage, e.ToolsImage)
	if err := controllerutil.SetControllerReference(run, job, e.Scheme); err != nil {
		return err
	}
	if err := e.Client.Create(ctx, job); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("creating job: %w", err)
	}
	return nil
}

// Cancel deletes the step's Job; its pod gets the usual grace period to stop.
func (e *JobExecutor) Cancel(ctx context.Context, run *tfv1.Run, jobName string) error {
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: jobName, Namespace: run.Namespace}}
	err := e.Client.Delete(ctx, job, client.PropagationPolicy(metav1.DeletePropagationBackground))
	return client.IgnoreNotFound(err)
}

// Observe reads the step's Job and its latest pod.
func (e *JobExecutor) Observe(ctx context.Context, run *tfv1.Run, jobName string) (Observation, error) {
	var job batchv1.Job
	key := client.ObjectKey{Namespace: run.Namespace, Name: jobName}
	if err := e.Client.Get(ctx, key, &job); err != nil {
		if apierrors.IsNotFound(err) {
			return Observation{
				Phase:   tfv1.RunFailed,
				Reason:  tfv1.ReasonPodFailed,
				Message: "the job of this step no longer exists",
			}, nil
		}
		return Observation{}, err
	}

	pod, attempts, err := e.latestPod(ctx, &job)
	if err != nil {
		return Observation{}, err
	}
	obs := Observation{Phase: tfv1.RunPending, Message: "waiting for the pod to start", Attempts: attempts}
	if pod != nil {
		obs.PodName = pod.Name
		obs.StartTime = pod.Status.StartTime
		obs.ExitCode = exitCode(pod)
		if pod.Status.Phase == corev1.PodRunning {
			obs.Phase = tfv1.RunRunning
			obs.Message = "running"
			if attempts > 1 {
				obs.Message = fmt.Sprintf("running, attempt %d", attempts)
			}
		}
		if msg := terminationMessage(pod); msg != "" {
			m := runner.ParseMessage(msg)
			obs.Outputs, obs.OutputsNote = m.Outputs, m.Dropped
		}
		if waiting := waitingReason(pod); waiting != "" {
			obs.Message = waiting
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
				obs.Message = "stopped after its timeout"
			case obs.ExitCode != nil:
				obs.Reason = tfv1.ReasonExitCode
				obs.Message = fmt.Sprintf("exited with code %d", *obs.ExitCode)
				if attempts > 1 {
					obs.Message += fmt.Sprintf(" after %d attempts", attempts)
				}
			default:
				obs.Reason = tfv1.ReasonPodFailed
				obs.Message = c.Message
			}
		}
	}
	return obs, nil
}

// waitingReason explains a container stuck before it starts, such as a
// missing Secret or an image that cannot be pulled.
func waitingReason(pod *corev1.Pod) string {
	for _, s := range append(append([]corev1.ContainerStatus{}, pod.Status.InitContainerStatuses...), pod.Status.ContainerStatuses...) {
		if w := s.State.Waiting; w != nil && w.Reason != "" && w.Reason != "ContainerCreating" && w.Reason != "PodInitializing" {
			if w.Message != "" {
				return w.Reason + ": " + w.Message
			}
			return w.Reason
		}
	}
	return ""
}

func terminationMessage(pod *corev1.Pod) string {
	for _, s := range pod.Status.ContainerStatuses {
		if s.Name == ContainerName && s.State.Terminated != nil {
			return s.State.Terminated.Message
		}
	}
	return ""
}

func (e *JobExecutor) latestPod(ctx context.Context, job *batchv1.Job) (*corev1.Pod, int32, error) {
	var pods corev1.PodList
	if err := e.Client.List(ctx, &pods,
		client.InNamespace(job.Namespace),
		client.MatchingLabels{batchv1.JobNameLabel: job.Name},
	); err != nil {
		return nil, 0, err
	}
	var latest *corev1.Pod
	for i := range pods.Items {
		p := &pods.Items[i]
		if latest == nil || p.CreationTimestamp.After(latest.CreationTimestamp.Time) {
			latest = p
		}
	}
	return latest, int32(len(pods.Items)), nil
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
