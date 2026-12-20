package executor

import (
	"context"
	"strings"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
)

func testScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := tfv1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return s
}

func sampleRun() *tfv1.Run {
	return &tfv1.Run{
		ObjectMeta: metav1.ObjectMeta{Name: "restart-abc12", Namespace: "ops", UID: "run-uid"},
		Spec:       tfv1.RunSpec{RunbookRef: "restart"},
	}
}

func sampleStep() Step {
	return Step{
		Name:               "main",
		JobName:            "restart-abc12",
		Runbook:            "restart",
		Command:            []string{"sh", "-ec", "kubectl rollout restart deploy/$TF_PARAM_SERVICE"},
		ServiceAccountName: "restarter",
		TimeoutSeconds:     120,
	}
}

func TestBuildJobRunsScriptInRunnerImage(t *testing.T) {
	step := sampleStep()
	step.Env = []corev1.EnvVar{{Name: "TF_PARAM_SERVICE", Value: "jellyfin"}}
	job := BuildJob(sampleRun(), step, "runner:1", "")

	c := job.Spec.Template.Spec.Containers[0]
	if c.Image != "runner:1" {
		t.Errorf("image = %q, want the runner image", c.Image)
	}
	if strings.Join(c.Command, " ") != "sh -ec kubectl rollout restart deploy/$TF_PARAM_SERVICE" {
		t.Errorf("command = %v", c.Command)
	}
	names := map[string]string{}
	for _, e := range c.Env {
		names[e.Name] = e.Value
	}
	if names["TF_RUN"] != "restart-abc12" || names["TF_RUNBOOK"] != "restart" || names["TF_STEP"] != "main" || names["TF_PARAM_SERVICE"] != "jellyfin" {
		t.Errorf("env = %v", c.Env)
	}
	if *job.Spec.BackoffLimit != 0 || *job.Spec.ActiveDeadlineSeconds != 120 {
		t.Errorf("a run must not retry and must stop at its timeout: %+v", job.Spec)
	}
	pod := job.Spec.Template.Spec
	if pod.ServiceAccountName != "restarter" || !*pod.AutomountServiceAccountToken {
		t.Errorf("the runbook's service account must be used with its token")
	}
	if pod.RestartPolicy != corev1.RestartPolicyNever {
		t.Errorf("restart policy = %s", pod.RestartPolicy)
	}
	if *c.SecurityContext.AllowPrivilegeEscalation || c.SecurityContext.Capabilities.Drop[0] != "ALL" {
		t.Errorf("container must drop privileges")
	}
	if job.Labels[LabelRun] != "restart-abc12" || job.Labels[LabelRunbook] != "restart" {
		t.Errorf("labels = %v", job.Labels)
	}
}

func TestBuildJobWithoutServiceAccountHasNoToken(t *testing.T) {
	step := sampleStep()
	step.ServiceAccountName = ""
	job := BuildJob(sampleRun(), step, "runner:1", "")
	if *job.Spec.Template.Spec.AutomountServiceAccountToken {
		t.Error("a runbook without its own account must not get an API token")
	}
}

func TestBuildJobWithOwnImageAndCommand(t *testing.T) {
	step := sampleStep()
	step.Image = "migrate:2"
	step.Command = []string{"/migrate", "--up"}
	c := BuildJob(sampleRun(), step, "runner:1", "").Spec.Template.Spec.Containers[0]
	if c.Image != "migrate:2" || strings.Join(c.Command, " ") != "/migrate --up" {
		t.Errorf("got image %q command %v", c.Image, c.Command)
	}
}

func TestBuildJobWithToolsWrapsTheCommand(t *testing.T) {
	step := sampleStep()
	step.Retries = 2
	step.Mask = []string{"PGPASSWORD", "TF_PARAM_TOKEN"}
	job := BuildJob(sampleRun(), step, "runner:1", "taskfleets:1")
	pod := job.Spec.Template.Spec
	if len(pod.InitContainers) != 1 || pod.InitContainers[0].Image != "taskfleets:1" {
		t.Fatalf("init containers = %+v", pod.InitContainers)
	}
	c := pod.Containers[0]
	if strings.Join(c.Command[:3], " ") != "/tf/bin/taskfleets exec --" || c.Command[3] != "sh" {
		t.Errorf("command = %v", c.Command)
	}
	env := map[string]string{}
	for _, e := range c.Env {
		env[e.Name] = e.Value
	}
	if env["TF_MASK"] != "PGPASSWORD,TF_PARAM_TOKEN" || env["TF_OUTPUTS"] != "/tf/outputs" {
		t.Errorf("env = %v", env)
	}
	if *job.Spec.BackoffLimit != 2 || job.Labels[LabelStep] != "main" {
		t.Errorf("retries and step label: %v %v", *job.Spec.BackoffLimit, job.Labels)
	}
}

func TestJobNameFitsLabels(t *testing.T) {
	if JobName("short") != "short" {
		t.Error("short names stay as they are")
	}
	long := strings.Repeat("a", 80)
	got := JobName(long)
	if len(got) > 52 || got == JobName(strings.Repeat("a", 79)) {
		t.Errorf("long names must be cut to 52 and stay unique, got %q", got)
	}
}

func TestObserveReadsJobAndPod(t *testing.T) {
	s := testScheme(t)
	run := sampleRun()

	cases := []struct {
		name       string
		conditions []batchv1.JobCondition
		pod        corev1.PodStatus
		phase      tfv1.RunPhase
		reason     string
	}{
		{
			name:  "running",
			pod:   corev1.PodStatus{Phase: corev1.PodRunning},
			phase: tfv1.RunRunning,
		},
		{
			name:       "succeeded",
			conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}},
			pod:        terminated(0),
			phase:      tfv1.RunSucceeded,
		},
		{
			name:       "failed with exit code",
			conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: "BackoffLimitExceeded"}},
			pod:        terminated(3),
			phase:      tfv1.RunFailed,
			reason:     tfv1.ReasonExitCode,
		},
		{
			name:       "timeout",
			conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: batchv1.JobReasonDeadlineExceeded}},
			pod:        corev1.PodStatus{Phase: corev1.PodFailed},
			phase:      tfv1.RunFailed,
			reason:     tfv1.ReasonTimeout,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			job := &batchv1.Job{
				ObjectMeta: metav1.ObjectMeta{Name: "restart-abc12", Namespace: "ops"},
				Status:     batchv1.JobStatus{Conditions: tc.conditions},
			}
			pod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name: "restart-abc12-x7k2p", Namespace: "ops",
					Labels: map[string]string{batchv1.JobNameLabel: "restart-abc12"},
				},
				Status: tc.pod,
			}
			c := fake.NewClientBuilder().WithScheme(s).WithObjects(job, pod).Build()
			obs, err := (&JobExecutor{Client: c, Scheme: s}).Observe(context.Background(), run, "restart-abc12")
			if err != nil {
				t.Fatal(err)
			}
			if obs.Phase != tc.phase || obs.Reason != tc.reason {
				t.Errorf("got %s/%s, want %s/%s (%s)", obs.Phase, obs.Reason, tc.phase, tc.reason, obs.Message)
			}
			if obs.PodName != "restart-abc12-x7k2p" {
				t.Errorf("pod name = %q", obs.PodName)
			}
		})
	}
}

func TestObserveMissingJobFailsTheRun(t *testing.T) {
	s := testScheme(t)
	run := sampleRun()
	c := fake.NewClientBuilder().WithScheme(s).Build()
	obs, err := (&JobExecutor{Client: c, Scheme: s}).Observe(context.Background(), run, "gone")
	if err != nil || obs.Phase != tfv1.RunFailed {
		t.Fatalf("got %+v, %v", obs, err)
	}
}

func TestStartIsIdempotent(t *testing.T) {
	s := testScheme(t)
	c := fake.NewClientBuilder().WithScheme(s).Build()
	e := &JobExecutor{Client: c, Scheme: s, RunnerImage: "runner:1"}
	for range 2 {
		if err := e.Start(context.Background(), sampleRun(), sampleStep()); err != nil {
			t.Fatal(err)
		}
	}
	var jobs batchv1.JobList
	if err := c.List(context.Background(), &jobs); err != nil {
		t.Fatal(err)
	}
	if len(jobs.Items) != 1 {
		t.Fatalf("got %d jobs, want 1", len(jobs.Items))
	}
	if jobs.Items[0].OwnerReferences[0].Name != "restart-abc12" {
		t.Error("the job must be owned by its run")
	}
}

func terminated(code int32) corev1.PodStatus {
	return corev1.PodStatus{
		Phase: corev1.PodSucceeded,
		ContainerStatuses: []corev1.ContainerStatus{{
			Name:  ContainerName,
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: code}},
		}},
	}
}

func TestObserveReadsOutputsAndAttempts(t *testing.T) {
	s := testScheme(t)
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: "j", Namespace: "ops"},
		Status:     batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}},
	}
	pod := func(name string, msg string, age int) *corev1.Pod {
		st := terminated(0)
		st.ContainerStatuses[0].State.Terminated.Message = msg
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name: name, Namespace: "ops", Labels: map[string]string{batchv1.JobNameLabel: "j"},
				CreationTimestamp: metav1.Unix(int64(1_700_000_000+age), 0),
			},
			Status: st,
		}
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(job, pod("j-1", "", 0), pod("j-2", `{"outputs":{"version":"1.2"}}`, 10)).Build()
	obs, err := (&JobExecutor{Client: c, Scheme: s}).Observe(context.Background(), sampleRun(), "j")
	if err != nil {
		t.Fatal(err)
	}
	if obs.Attempts != 2 || obs.PodName != "j-2" || obs.Outputs["version"] != "1.2" {
		t.Errorf("obs = %+v", obs)
	}
}
