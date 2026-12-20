package controller

import (
	"context"
	"slices"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/executor"
)

// scripted is an executor whose steps end the way a test says.
type scripted struct {
	started []executor.Step
	// outcome of each step by name; steps not listed keep running
	outcome   map[string]executor.Observation
	cancelled []string
}

func (s *scripted) Start(_ context.Context, _ *tfv1.Run, step executor.Step) error {
	if !slices.ContainsFunc(s.started, func(x executor.Step) bool { return x.JobName == step.JobName }) {
		s.started = append(s.started, step)
	}
	return nil
}

func (s *scripted) Observe(_ context.Context, _ *tfv1.Run, jobName string) (executor.Observation, error) {
	for _, st := range s.started {
		if st.JobName == jobName {
			if obs, ok := s.outcome[st.Name]; ok {
				return obs, nil
			}
			return executor.Observation{Phase: tfv1.RunRunning, Message: "running", PodName: jobName + "-pod"}, nil
		}
	}
	return executor.Observation{Phase: tfv1.RunFailed, Reason: tfv1.ReasonPodFailed, Message: "job gone"}, nil
}

func (s *scripted) Cancel(_ context.Context, _ *tfv1.Run, jobName string) error {
	s.cancelled = append(s.cancelled, jobName)
	return nil
}

func (s *scripted) step(name string) *executor.Step {
	for i := range s.started {
		if s.started[i].Name == name {
			return &s.started[i]
		}
	}
	return nil
}

func ok(outputs map[string]string) executor.Observation {
	return executor.Observation{Phase: tfv1.RunSucceeded, Message: "exit code 0", ExitCode: new(int32(0)), Outputs: outputs}
}

func failed() executor.Observation {
	return executor.Observation{Phase: tfv1.RunFailed, Reason: tfv1.ReasonExitCode, Message: "exit code 1", ExitCode: new(int32(1))}
}

func stepsRunbook(steps ...tfv1.Step) *tfv1.Runbook {
	rb := runbook()
	rb.Spec.Script = nil
	rb.Spec.Steps = steps
	return rb
}

func scriptStep(name string) tfv1.Step {
	return tfv1.Step{Name: name, Script: new("echo " + name)}
}

func newStepsEnv(t *testing.T, objs ...client.Object) (*env, *scripted) {
	t.Helper()
	e := newEnv(t, objs...)
	s := &scripted{outcome: map[string]executor.Observation{}}
	e.r.Executor = s
	return e, s
}

func envValue(step *executor.Step, name string) (corev1.EnvVar, bool) {
	for _, e := range step.Env {
		if e.Name == name {
			return e, true
		}
	}
	return corev1.EnvVar{}, false
}

func phases(run *tfv1.Run) []tfv1.StepPhase {
	var out []tfv1.StepPhase
	for _, s := range run.Status.Steps {
		out = append(out, s.Phase)
	}
	return out
}

func TestStepsRunInOrderAndPassOutputs(t *testing.T) {
	rb := stepsRunbook(scriptStep("build"), scriptStep("deploy"))
	e, s := newStepsEnv(t, rb, newRun("r1", map[string]string{"service": "api"}, time.Unix(1, 0)))

	e.reconcile("r1")
	if len(s.started) != 1 || s.started[0].Name != "build" {
		t.Fatalf("started %+v, want only build", s.started)
	}
	if s.started[0].JobName != executor.StepJobName("r1", "build") {
		t.Errorf("job name = %s", s.started[0].JobName)
	}
	e.reconcile("r1")
	run := e.run("r1")
	if run.Status.Phase != tfv1.RunRunning || run.Status.Message != "step build: running" {
		t.Errorf("status = %s %q", run.Status.Phase, run.Status.Message)
	}

	s.outcome["build"] = ok(map[string]string{"image-tag": "v2"})
	e.reconcile("r1")
	deploy := s.step("deploy")
	if deploy == nil {
		t.Fatal("deploy did not start after build")
	}
	if v, found := envValue(deploy, "TF_OUT_BUILD_IMAGE_TAG"); !found || v.Value != "v2" {
		t.Errorf("deploy env = %+v", deploy.Env)
	}

	s.outcome["deploy"] = ok(nil)
	e.reconcile("r1")
	e.reconcile("r1")
	run = e.run("r1")
	if run.Status.Phase != tfv1.RunSucceeded || run.Status.CompletionTime == nil {
		t.Fatalf("status = %+v", run.Status)
	}
	if got := phases(run); !slices.Equal(got, []tfv1.StepPhase{tfv1.StepSucceeded, tfv1.StepSucceeded}) {
		t.Errorf("phases = %v", got)
	}
	if run.Status.Steps[0].Outputs["image-tag"] != "v2" {
		t.Errorf("outputs = %v", run.Status.Steps[0].Outputs)
	}
}

func TestFailedStepSkipsTheRestButRunsCleanup(t *testing.T) {
	cleanup := scriptStep("cleanup")
	cleanup.When = tfv1.WhenOnFailure
	always := scriptStep("report")
	always.When = tfv1.WhenAlways
	rb := stepsRunbook(scriptStep("migrate"), scriptStep("deploy"), cleanup, always)
	e, s := newStepsEnv(t, rb, newRun("r1", map[string]string{"service": "api"}, time.Unix(1, 0)))

	s.outcome["migrate"] = failed()
	s.outcome["cleanup"] = ok(nil)
	s.outcome["report"] = ok(nil)
	for range 4 {
		e.reconcile("r1")
	}
	run := e.run("r1")
	want := []tfv1.StepPhase{tfv1.StepFailed, tfv1.StepSkipped, tfv1.StepSucceeded, tfv1.StepSucceeded}
	if got := phases(run); !slices.Equal(got, want) {
		t.Fatalf("phases = %v, want %v", got, want)
	}
	if s.step("deploy") != nil {
		t.Error("deploy ran after migrate failed")
	}
	if run.Status.Phase != tfv1.RunFailed || run.Status.Reason != tfv1.ReasonStepFailed ||
		run.Status.Message != "step migrate: exit code 1" {
		t.Errorf("status = %s %s %q", run.Status.Phase, run.Status.Reason, run.Status.Message)
	}
}

func TestOnFailureStepIsSkippedWhenAllGoesWell(t *testing.T) {
	cleanup := scriptStep("cleanup")
	cleanup.When = tfv1.WhenOnFailure
	rb := stepsRunbook(scriptStep("deploy"), cleanup)
	e, s := newStepsEnv(t, rb, newRun("r1", map[string]string{"service": "api"}, time.Unix(1, 0)))
	s.outcome["deploy"] = ok(nil)
	e.reconcile("r1")
	e.reconcile("r1")
	run := e.run("r1")
	if run.Status.Phase != tfv1.RunSucceeded || run.Status.Steps[1].Phase != tfv1.StepSkipped {
		t.Fatalf("status = %+v", run.Status)
	}
}

func TestContinueOnErrorDoesNotFailTheRun(t *testing.T) {
	lint := scriptStep("lint")
	lint.ContinueOnError = true
	rb := stepsRunbook(lint, scriptStep("deploy"))
	e, s := newStepsEnv(t, rb, newRun("r1", map[string]string{"service": "api"}, time.Unix(1, 0)))
	s.outcome["lint"] = failed()
	s.outcome["deploy"] = ok(nil)
	for range 3 {
		e.reconcile("r1")
	}
	run := e.run("r1")
	if run.Status.Phase != tfv1.RunSucceeded {
		t.Fatalf("status = %+v", run.Status)
	}
	if run.Status.Steps[0].Message != "exit code 1 (the run goes on)" {
		t.Errorf("lint message = %q", run.Status.Steps[0].Message)
	}
}

func TestSingleScriptKeepsTheRunNameAsJob(t *testing.T) {
	e, s := newStepsEnv(t, runbook(), newRun("r1", map[string]string{"service": "api"}, time.Unix(1, 0)))
	e.reconcile("r1")
	if len(s.started) != 1 || s.started[0].Name != MainStep || s.started[0].JobName != "r1" {
		t.Fatalf("started %+v", s.started)
	}
	s.outcome[MainStep] = failed()
	e.reconcile("r1")
	run := e.run("r1")
	// one step: the run fails the way the step did, with no "step main:"
	if run.Status.Reason != tfv1.ReasonExitCode || run.Status.Message != "exit code 1" || *run.Status.ExitCode != 1 {
		t.Errorf("status = %+v", run.Status)
	}
}

func TestSecretParamsAndEnvAreMasked(t *testing.T) {
	rb := runbook()
	rb.Spec.Params = append(rb.Spec.Params, tfv1.Param{Name: "db-password", Type: tfv1.ParamSecret, Required: true})
	rb.Spec.Env = []tfv1.EnvVar{
		{Name: "REGION", Value: new("eu")},
		{Name: "API_KEY", Secret: &tfv1.SecretKey{Name: "creds", Key: "key"}},
	}
	run := newRun("r1", map[string]string{"service": "api"}, time.Unix(1, 0))
	run.Spec.SecretParams = &tfv1.SecretParams{SecretName: "r1-secrets", Names: []string{"db-password"}}
	e, s := newStepsEnv(t, rb, run)
	e.reconcile("r1")

	step := s.step(MainStep)
	if step == nil {
		t.Fatalf("not started: %+v", e.run("r1").Status)
	}
	pw, _ := envValue(step, "TF_PARAM_DB_PASSWORD")
	if pw.ValueFrom == nil || pw.ValueFrom.SecretKeyRef.Name != "r1-secrets" || pw.ValueFrom.SecretKeyRef.Key != "db-password" {
		t.Errorf("secret param env = %+v", pw)
	}
	if v, _ := envValue(step, "REGION"); v.Value != "eu" {
		t.Errorf("REGION = %+v", v)
	}
	if !slices.Equal(step.Mask, []string{"TF_PARAM_DB_PASSWORD", "API_KEY"}) {
		t.Errorf("mask = %v", step.Mask)
	}
}

func TestMissingSecretParamFailsTheRun(t *testing.T) {
	rb := runbook()
	rb.Spec.Params = append(rb.Spec.Params, tfv1.Param{Name: "db-password", Type: tfv1.ParamSecret, Required: true})
	e, s := newStepsEnv(t, rb, newRun("r1", map[string]string{"service": "api"}, time.Unix(1, 0)))
	e.reconcile("r1")
	run := e.run("r1")
	if run.Status.Reason != tfv1.ReasonInvalidParams || run.Status.Message != "db-password is required" {
		t.Errorf("status = %+v", run.Status)
	}
	if len(s.started) != 0 {
		t.Error("a step started")
	}
}

func TestRunbookStepStartsAChildRun(t *testing.T) {
	child := runbook()
	child.Name, child.UID = "notify", "child-uid"
	parent := stepsRunbook(scriptStep("build"), tfv1.Step{
		Name: "tell", Runbook: "notify",
		Params: map[string]string{"service": "$(params.service)@$(steps.build.outputs.version)"},
	})
	parent.Name = "release"
	run := newRun("r1", map[string]string{"service": "api"}, time.Unix(1, 0))
	run.Spec.RunbookRef = "release"
	run.UID = "r1-uid"
	e, s := newStepsEnv(t, parent, child, run)

	s.outcome["build"] = ok(map[string]string{"version": "1.4"})
	e.reconcile("r1")
	e.reconcile("r1")
	childName := childName(run, "tell")
	kid := e.run(childName)
	if kid.Spec.RunbookRef != "notify" || kid.Spec.Params["service"] != "api@1.4" {
		t.Fatalf("child spec = %+v", kid.Spec)
	}
	if p := kid.Spec.Parent; p == nil || p.Run != "r1" || p.Step != "tell" || p.Depth != 1 {
		t.Errorf("parent = %+v", kid.Spec.Parent)
	}
	if len(kid.OwnerReferences) != 1 || kid.OwnerReferences[0].UID != "r1-uid" ||
		kid.OwnerReferences[0].Controller != nil {
		t.Errorf("owner refs = %+v", kid.OwnerReferences)
	}
	if reqs := parentOf(e.ctx, kid); len(reqs) != 1 || reqs[0].Name != "r1" {
		t.Errorf("parentOf = %v", reqs)
	}

	// the child runs its own script, then the parent sees it end
	e.reconcile(childName)
	s.outcome[MainStep] = ok(map[string]string{"sent": "yes"})
	e.reconcile(childName)
	if got := e.run(childName).Status.Phase; got != tfv1.RunSucceeded {
		t.Fatalf("child phase = %s", got)
	}
	e.reconcile("r1")
	parentRun := e.run("r1")
	if parentRun.Status.Phase != tfv1.RunSucceeded || parentRun.Status.Steps[1].Outputs["sent"] != "yes" {
		t.Fatalf("parent status = %+v", parentRun.Status)
	}
}

func TestSecretParamCannotBePassedToAChild(t *testing.T) {
	parent := stepsRunbook(tfv1.Step{Name: "tell", Runbook: "notify", Params: map[string]string{"service": "$(params.token)"}})
	parent.Spec.Params = append(parent.Spec.Params, tfv1.Param{Name: "token", Type: tfv1.ParamSecret})
	e, _ := newStepsEnv(t, parent, newRun("r1", map[string]string{"service": "api"}, time.Unix(1, 0)))
	e.reconcile("r1")
	run := e.run("r1")
	if run.Status.Phase != tfv1.RunFailed || run.Status.Steps[0].Reason != tfv1.ReasonInvalidParams {
		t.Fatalf("status = %+v", run.Status)
	}
}

func TestRunbooksCannotNestTooDeep(t *testing.T) {
	rb := stepsRunbook(tfv1.Step{Name: "again", Runbook: "restart"})
	run := newRun("r1", map[string]string{"service": "api"}, time.Unix(1, 0))
	run.Spec.Parent = &tfv1.ParentRun{Run: "r0", Step: "again", Depth: MaxDepth}
	e, _ := newStepsEnv(t, rb, run)
	e.reconcile("r1")
	got := e.run("r1")
	if got.Status.Phase != tfv1.RunFailed || got.Status.Steps[0].Reason != tfv1.ReasonTooDeep {
		t.Fatalf("status = %+v", got.Status)
	}
}

func TestCancelStopsTheCurrentStepAndSkipsTheRest(t *testing.T) {
	rb := stepsRunbook(scriptStep("build"), scriptStep("deploy"))
	e, s := newStepsEnv(t, rb, newRun("r1", map[string]string{"service": "api"}, time.Unix(1, 0)))
	e.reconcile("r1")
	e.patchRun("r1", func(r *tfv1.Run) {
		r.Spec.Cancel = &tfv1.CancelRequest{By: "ana", At: metav1.NewTime(e.clock)}
	})
	e.reconcile("r1")
	run := e.run("r1")
	if !slices.Equal(s.cancelled, []string{executor.StepJobName("r1", "build")}) {
		t.Errorf("cancelled %v", s.cancelled)
	}
	want := []tfv1.StepPhase{tfv1.StepFailed, tfv1.StepSkipped}
	if got := phases(run); !slices.Equal(got, want) || run.Status.Reason != tfv1.ReasonCancelled {
		t.Errorf("phases = %v, status = %+v", got, run.Status)
	}
}
