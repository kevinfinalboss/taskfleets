package controller

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/executor"
	"github.com/kevinfinalboss/taskfleets/internal/params"
)

// MaxDepth is how many levels of runbooks calling runbooks a run may have.
const MaxDepth = 3

// MainStep names the one step of a runbook without steps.
const MainStep = "main"

// started reports whether the run got past its checks and approval.
func started(run *tfv1.Run) bool {
	return len(run.Status.Steps) > 0 || run.Status.JobName != ""
}

// legacySteps gives runs started before steps existed their one step.
func legacySteps(run *tfv1.Run) {
	if len(run.Status.Steps) > 0 || run.Status.JobName == "" {
		return
	}
	run.Status.Steps = []tfv1.StepStatus{{
		Name: MainStep, Phase: tfv1.StepRunning, JobName: run.Status.JobName, PodName: run.Status.PodName,
		StartTime: run.Status.StartTime,
	}}
}

// stepsOf is the runbook's steps; a runbook without steps has one, made of
// its script or command.
func stepsOf(rb *tfv1.Runbook) []tfv1.Step {
	if len(rb.Spec.Steps) > 0 {
		return rb.Spec.Steps
	}
	return []tfv1.Step{{
		Name: MainStep, Script: rb.Spec.Script, Command: rb.Spec.Command, Retries: rb.Spec.Retries,
	}}
}

func initialSteps(rb *tfv1.Runbook) []tfv1.StepStatus {
	steps := stepsOf(rb)
	out := make([]tfv1.StepStatus, len(steps))
	for i, s := range steps {
		out[i] = tfv1.StepStatus{Name: s.Name, Phase: tfv1.StepPending}
	}
	return out
}

// checkSecretParams makes sure every required secret param has a value in
// the run's Secret, and that nothing else claims to.
func checkSecretParams(rb *tfv1.Runbook, run *tfv1.Run) string {
	given := map[string]bool{}
	if sp := run.Spec.SecretParams; sp != nil {
		for _, n := range sp.Names {
			given[n] = true
		}
	}
	var problems []string
	for _, p := range rb.Spec.Params {
		if p.Type != tfv1.ParamSecret {
			delete(given, p.Name)
			continue
		}
		if p.Required && !given[p.Name] {
			problems = append(problems, p.Name+" is required")
		}
		delete(given, p.Name)
	}
	for _, n := range slices.Sorted(maps.Keys(given)) {
		problems = append(problems, n+" is not a secret param of this runbook")
	}
	return strings.Join(problems, "; ")
}

// blocked reports whether a step before i failed in a way that fails the run.
func blocked(run *tfv1.Run, specs []tfv1.Step, i int) bool {
	for j := range i {
		if run.Status.Steps[j].Phase == tfv1.StepFailed && !specs[j].ContinueOnError {
			return true
		}
	}
	return false
}

func shouldRun(when tfv1.StepWhen, failed bool) bool {
	switch when {
	case tfv1.WhenAlways:
		return true
	case tfv1.WhenOnFailure:
		return failed
	default:
		return !failed
	}
}

// advance moves the run's steps forward: it observes the step that is going,
// and starts the next one when it ends. Steps that should not run are
// skipped on the way.
func (r *RunReconciler) advance(ctx context.Context, run *tfv1.Run, rb *tfv1.Runbook) (ctrl.Result, error) {
	specs := stepsOf(rb)
	if len(specs) != len(run.Status.Steps) || !sameNames(specs, run.Status.Steps) {
		// the runbook's steps changed while the run was going; follow the
		// steps it started with by name, and give up on the rest
		specs = alignSteps(specs, run.Status.Steps)
	}
	before := run.Status.DeepCopy()
	beforePhase := before.Phase

	for i := range run.Status.Steps {
		st := &run.Status.Steps[i]
		if st.Phase.Finished() {
			continue
		}
		spec := specs[i]
		if st.JobName == "" && st.RunName == "" {
			if !shouldRun(spec.When, blocked(run, specs, i)) {
				st.Phase = tfv1.StepSkipped
				st.Message = skipReason(spec.When)
				continue
			}
			if err := r.startStep(ctx, run, rb, spec, i); err != nil {
				return ctrl.Result{}, err
			}
			if !st.Phase.Finished() {
				break
			}
			continue
		}
		if err := r.observeStep(ctx, run, spec, st); err != nil {
			return ctrl.Result{}, err
		}
		if !st.Phase.Finished() {
			break
		}
	}

	r.summarize(run, rb, specs)
	if !equalRunStatus(before, &run.Status) {
		if err := r.Status().Update(ctx, run); err != nil {
			return ctrl.Result{}, err
		}
		if run.Status.Phase != beforePhase {
			r.transitioned(run, rb)
		}
		if err := r.recordLastRun(ctx, rb, run); err != nil {
			return ctrl.Result{}, err
		}
	}
	if run.Status.Phase.Finished() {
		logf.FromContext(ctx).Info("run finished", "phase", run.Status.Phase, "reason", run.Status.Reason)
		return ctrl.Result{}, r.prune(ctx, rb)
	}
	return ctrl.Result{RequeueAfter: r.PollInterval}, nil
}

func skipReason(when tfv1.StepWhen) string {
	if when == tfv1.WhenOnFailure {
		return "skipped: no step before it failed"
	}
	return "skipped: a step before it failed"
}

func sameNames(specs []tfv1.Step, status []tfv1.StepStatus) bool {
	for i := range specs {
		if specs[i].Name != status[i].Name {
			return false
		}
	}
	return true
}

// alignSteps matches status entries to the runbook's steps by name. Steps
// the runbook no longer has become steps that fail at once.
func alignSteps(specs []tfv1.Step, status []tfv1.StepStatus) []tfv1.Step {
	byName := map[string]tfv1.Step{}
	for _, s := range specs {
		byName[s.Name] = s
	}
	out := make([]tfv1.Step, len(status))
	for i, st := range status {
		if s, ok := byName[st.Name]; ok {
			out[i] = s
		} else {
			out[i] = tfv1.Step{Name: st.Name}
		}
	}
	return out
}

// startStep starts step i: a Job for a script or command, or a run of
// another runbook.
func (r *RunReconciler) startStep(ctx context.Context, run *tfv1.Run, rb *tfv1.Runbook, spec tfv1.Step, i int) error {
	st := &run.Status.Steps[i]
	now := metav1.NewTime(r.Now())
	fail := func(reason, msg string) {
		st.Phase, st.Reason, st.Message = tfv1.StepFailed, reason, msg
		st.StartTime, st.CompletionTime = &now, &now
	}
	if spec.Runbook != "" {
		return r.startChild(ctx, run, spec, st, fail)
	}
	if spec.Script == nil && len(spec.Command) == 0 {
		fail(tfv1.ReasonPodFailed, "the runbook no longer has this step")
		return nil
	}
	resolved, err := params.Resolve(rb.Spec.Params, run.Spec.Params)
	if err != nil {
		fail(tfv1.ReasonInvalidParams, err.Error())
		return nil
	}
	step := r.buildStep(run, rb, spec, resolved, i)
	if err := r.Executor.Start(ctx, run, step); err != nil {
		return err
	}
	st.JobName = step.JobName
	st.Phase = tfv1.StepPending
	st.Message = "waiting for the pod to start"
	r.event(run, corev1.EventTypeNormal, "StepStarted", "Start", "step %s started job %s", spec.Name, step.JobName)
	return nil
}

// buildStep turns a step of the runbook into what the executor runs.
func (r *RunReconciler) buildStep(run *tfv1.Run, rb *tfv1.Runbook, spec tfv1.Step, resolved map[string]string, i int) executor.Step {
	jobName := executor.JobName(run.Name)
	if len(rb.Spec.Steps) > 0 {
		jobName = executor.StepJobName(run.Name, spec.Name)
	}
	command := spec.Command
	if spec.Script != nil {
		command = []string{"sh", "-ec", *spec.Script}
	}
	image := spec.Image
	if image == "" {
		image = rb.Spec.Image
	}
	sa := spec.ServiceAccountName
	if sa == "" {
		sa = rb.Spec.ServiceAccountName
	}
	timeout := spec.TimeoutSeconds
	if timeout == 0 {
		timeout = rb.Spec.TimeoutSeconds
	}

	env := params.Env(resolved)
	var mask []string
	if sp := run.Spec.SecretParams; sp != nil {
		for _, n := range slices.Sorted(slices.Values(sp.Names)) {
			name := params.EnvName(n)
			env = append(env, secretEnv(name, sp.SecretName, n))
			mask = append(mask, name)
		}
	}
	for _, e := range mergeEnv(rb.Spec.Env, spec.Env) {
		if e.Secret != nil {
			env = append(env, secretEnv(e.Name, e.Secret.Name, e.Secret.Key))
			mask = append(mask, e.Name)
		} else if e.Value != nil {
			env = append(env, corev1.EnvVar{Name: e.Name, Value: *e.Value})
		}
	}
	for _, prev := range run.Status.Steps[:i] {
		for _, k := range slices.Sorted(maps.Keys(prev.Outputs)) {
			env = append(env, corev1.EnvVar{Name: OutputEnv(prev.Name, k), Value: prev.Outputs[k]})
		}
	}
	return executor.Step{
		Name: spec.Name, JobName: jobName, Runbook: rb.Name,
		Image: image, Command: command, ServiceAccountName: sa,
		TimeoutSeconds: timeout, Retries: spec.Retries, Env: env, Mask: mask,
	}
}

// OutputEnv is the variable an output of an earlier step reaches later
// steps as: TF_OUT_<STEP>_<KEY>.
func OutputEnv(step, key string) string {
	up := func(s string) string { return strings.ToUpper(strings.ReplaceAll(s, "-", "_")) }
	return "TF_OUT_" + up(step) + "_" + up(key)
}

func secretEnv(name, secret, key string) corev1.EnvVar {
	return corev1.EnvVar{Name: name, ValueFrom: &corev1.EnvVarSource{
		SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: secret}, Key: key},
	}}
}

// mergeEnv is the runbook's variables with the step's on top.
func mergeEnv(runbook, step []tfv1.EnvVar) []tfv1.EnvVar {
	out := slices.Clone(runbook)
	for _, e := range step {
		i := slices.IndexFunc(out, func(x tfv1.EnvVar) bool { return x.Name == e.Name })
		if i >= 0 {
			out[i] = e
		} else {
			out = append(out, e)
		}
	}
	return out
}

var reference = regexp.MustCompile(`\$\(([a-z]+)\.([A-Za-z0-9_.-]+)\)`)

// expand fills $(params.x) and $(steps.s.outputs.k) in a child run's params.
func expand(value string, run *tfv1.Run, resolved map[string]string, secret map[string]bool) (string, error) {
	var problem error
	out := reference.ReplaceAllStringFunc(value, func(m string) string {
		parts := reference.FindStringSubmatch(m)
		switch parts[1] {
		case "params":
			if secret[parts[2]] {
				problem = fmt.Errorf("%s is a secret param and cannot be passed to another runbook", parts[2])
				return ""
			}
			return resolved[parts[2]]
		case "steps":
			step, key, ok := strings.Cut(parts[2], ".outputs.")
			if !ok {
				problem = fmt.Errorf("%s: use $(steps.<step>.outputs.<key>)", m)
				return ""
			}
			for _, s := range run.Status.Steps {
				if s.Name == step {
					return s.Outputs[key]
				}
			}
			problem = fmt.Errorf("%s: no step %s before this one", m, step)
			return ""
		}
		problem = fmt.Errorf("%s: only params and steps can be referenced", m)
		return ""
	})
	return out, problem
}

// childName is the run a step of another runbook starts; the same name each
// time, so a retried reconcile finds the run it already started.
func childName(run *tfv1.Run, step string) string {
	return executor.JobName(run.Name + "-" + step)
}

func (r *RunReconciler) startChild(ctx context.Context, run *tfv1.Run, spec tfv1.Step, st *tfv1.StepStatus, fail func(string, string)) error {
	depth := int32(1)
	if p := run.Spec.Parent; p != nil {
		depth = p.Depth + 1
	}
	if depth > MaxDepth {
		fail(tfv1.ReasonTooDeep, fmt.Sprintf("runbooks call each other more than %d levels deep", MaxDepth))
		return nil
	}
	var parentRB tfv1.Runbook
	if err := r.Get(ctx, client.ObjectKey{Namespace: run.Namespace, Name: run.Spec.RunbookRef}, &parentRB); err != nil {
		return err
	}
	resolved, err := params.Resolve(parentRB.Spec.Params, run.Spec.Params)
	if err != nil {
		fail(tfv1.ReasonInvalidParams, err.Error())
		return nil
	}
	secret := map[string]bool{}
	for _, p := range parentRB.Spec.Params {
		if p.Type == tfv1.ParamSecret {
			secret[p.Name] = true
		}
	}
	values := map[string]string{}
	for _, k := range slices.Sorted(maps.Keys(spec.Params)) {
		v, err := expand(spec.Params[k], run, resolved, secret)
		if err != nil {
			fail(tfv1.ReasonInvalidParams, err.Error())
			return nil
		}
		values[k] = v
	}
	child := &tfv1.Run{
		ObjectMeta: metav1.ObjectMeta{
			Name:      childName(run, spec.Name),
			Namespace: run.Namespace,
			Labels: map[string]string{
				executor.LabelRunbook:   spec.Runbook,
				executor.LabelManagedBy: executor.ManagedBy,
				LabelParentRun:          run.Name,
			},
		},
		Spec: tfv1.RunSpec{
			RunbookRef:  spec.Runbook,
			Params:      values,
			RequestedBy: run.Spec.RequestedBy,
			Trigger:     "step " + spec.Name + " of run " + run.Name,
			Parent:      &tfv1.ParentRun{Run: run.Name, Step: spec.Name, Depth: depth},
		},
	}
	// the parent owns the child without controlling it: the runbook stays
	// its controller, and deleting the parent deletes the child
	child.OwnerReferences = []metav1.OwnerReference{{
		APIVersion: tfv1.GroupVersion.String(), Kind: "Run", Name: run.Name, UID: run.UID,
	}}
	if err := r.Create(ctx, child); err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	st.RunName = child.Name
	st.Phase = tfv1.StepRunning
	st.Message = "running " + spec.Runbook + " as run " + child.Name
	now := metav1.NewTime(r.Now())
	st.StartTime = &now
	r.event(run, corev1.EventTypeNormal, "StepStarted", "Start", "step %s started run %s", spec.Name, child.Name)
	return nil
}

// LabelParentRun marks runs a step of another run started.
const LabelParentRun = "taskfleets.com/parent-run"

func (r *RunReconciler) observeStep(ctx context.Context, run *tfv1.Run, spec tfv1.Step, st *tfv1.StepStatus) error {
	if st.RunName != "" {
		return r.observeChild(ctx, run, st)
	}
	obs, err := r.Executor.Observe(ctx, run, st.JobName)
	if err != nil {
		return err
	}
	if obs.PodName != "" {
		st.PodName = obs.PodName
	}
	if obs.ExitCode != nil {
		st.ExitCode = obs.ExitCode
	}
	if obs.StartTime != nil {
		st.StartTime = obs.StartTime
	}
	if obs.Attempts > 0 {
		st.Attempts = obs.Attempts
	}
	st.Message = obs.Message
	st.Reason = obs.Reason
	switch obs.Phase {
	case tfv1.RunRunning:
		st.Phase = tfv1.StepRunning
	case tfv1.RunSucceeded, tfv1.RunFailed:
		st.Phase = tfv1.StepSucceeded
		if obs.Phase == tfv1.RunFailed {
			st.Phase = tfv1.StepFailed
		}
		st.CompletionTime = obs.CompletionTime
		if st.CompletionTime == nil {
			now := metav1.NewTime(r.Now())
			st.CompletionTime = &now
		}
		if len(obs.Outputs) > 0 {
			st.Outputs = obs.Outputs
		}
		if obs.OutputsNote != "" {
			st.Message += "; " + obs.OutputsNote
		}
		if st.Phase == tfv1.StepFailed && spec.ContinueOnError {
			st.Message += " (the run goes on)"
		}
	default:
		st.Phase = tfv1.StepPending
	}
	return nil
}

func (r *RunReconciler) observeChild(ctx context.Context, run *tfv1.Run, st *tfv1.StepStatus) error {
	var child tfv1.Run
	err := r.Get(ctx, client.ObjectKey{Namespace: run.Namespace, Name: st.RunName}, &child)
	if apierrors.IsNotFound(err) {
		now := metav1.NewTime(r.Now())
		st.Phase, st.Reason, st.Message, st.CompletionTime = tfv1.StepFailed, tfv1.ReasonPodFailed, "run "+st.RunName+" no longer exists", &now
		return nil
	}
	if err != nil {
		return err
	}
	switch child.Status.Phase {
	case tfv1.RunSucceeded, tfv1.RunFailed:
		st.Phase = tfv1.StepSucceeded
		if child.Status.Phase == tfv1.RunFailed {
			st.Phase = tfv1.StepFailed
			st.Reason = child.Status.Reason
		}
		st.Message = "run " + child.Name + ": " + child.Status.Message
		st.CompletionTime = child.Status.CompletionTime
		st.ExitCode = child.Status.ExitCode
		outputs := map[string]string{}
		for _, cs := range child.Status.Steps {
			maps.Copy(outputs, cs.Outputs)
		}
		if len(outputs) > 0 {
			st.Outputs = outputs
		}
	case tfv1.RunAwaitingApproval:
		st.Message = "run " + child.Name + " is waiting for approval"
	default:
		st.Message = "run " + child.Name + ": " + orDefault(child.Status.Message, "starting")
	}
	return nil
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// summarize derives the run's own status from its steps.
func (r *RunReconciler) summarize(run *tfv1.Run, rb *tfv1.Runbook, specs []tfv1.Step) {
	s := &run.Status
	var current *tfv1.StepStatus
	done := true
	var failed *tfv1.StepStatus
	for i := range s.Steps {
		st := &s.Steps[i]
		if st.StartTime != nil && s.StartTime == nil {
			s.StartTime = st.StartTime
		}
		if st.JobName != "" || st.RunName != "" {
			current = st
		}
		if !st.Phase.Finished() {
			done = false
		}
		if failed == nil && st.Phase == tfv1.StepFailed && !specs[i].ContinueOnError {
			failed = st
		}
	}
	if current != nil {
		if current.JobName != "" {
			s.JobName = current.JobName
		}
		if current.PodName != "" {
			s.PodName = current.PodName
		}
		if current.ExitCode != nil {
			s.ExitCode = current.ExitCode
		}
	}
	single := len(rb.Spec.Steps) == 0 && len(s.Steps) == 1
	if !done {
		s.Phase = tfv1.RunPending
		if current != nil && (current.Phase == tfv1.StepRunning || s.StartTime != nil) {
			s.Phase = tfv1.RunRunning
		}
		if current != nil {
			s.Message = current.Message
			if !single {
				s.Message = "step " + current.Name + ": " + current.Message
			}
		}
		return
	}
	end := r.Now()
	for _, st := range s.Steps {
		if st.CompletionTime != nil && st.CompletionTime.After(end) {
			end = st.CompletionTime.Time
		}
	}
	if s.CompletionTime == nil {
		last := metav1.NewTime(end)
		for _, st := range slices.Backward(s.Steps) {
			if st.CompletionTime != nil {
				last = *st.CompletionTime
				break
			}
		}
		s.CompletionTime = &last
	}
	if failed == nil {
		s.Phase = tfv1.RunSucceeded
		s.Reason = ""
		s.Message = "finished successfully"
		return
	}
	s.Phase = tfv1.RunFailed
	s.ExitCode = failed.ExitCode
	if single {
		s.Reason = failed.Reason
		s.Message = failed.Message
		return
	}
	s.Reason = tfv1.ReasonStepFailed
	s.Message = "step " + failed.Name + ": " + failed.Message
}

// cancelSteps stops the step that is going and skips the rest.
func (r *RunReconciler) cancelSteps(ctx context.Context, run *tfv1.Run, rb *tfv1.Runbook, by string) error {
	for i := range run.Status.Steps {
		st := &run.Status.Steps[i]
		if st.Phase.Finished() {
			continue
		}
		switch {
		case st.JobName != "":
			if err := r.Executor.Cancel(ctx, run, st.JobName); err != nil {
				return err
			}
		case st.RunName != "":
			var child tfv1.Run
			err := r.Get(ctx, client.ObjectKey{Namespace: run.Namespace, Name: st.RunName}, &child)
			if err == nil && child.Spec.Cancel == nil && !child.Status.Phase.Finished() {
				patch := client.MergeFrom(child.DeepCopy())
				child.Spec.Cancel = &tfv1.CancelRequest{By: by, At: metav1.NewTime(r.Now())}
				if err := r.Patch(ctx, &child, patch); err != nil {
					return err
				}
			} else if client.IgnoreNotFound(err) != nil {
				return err
			}
		}
		now := metav1.NewTime(r.Now())
		if st.JobName != "" || st.RunName != "" {
			st.Phase, st.Reason, st.Message = tfv1.StepFailed, tfv1.ReasonCancelled, "cancelled by "+by
		} else {
			st.Phase, st.Message = tfv1.StepSkipped, "skipped: the run was cancelled"
		}
		st.CompletionTime = &now
	}
	return r.finish(ctx, run, rb, tfv1.ReasonCancelled, "cancelled by "+by)
}

func equalRunStatus(a, b *tfv1.RunStatus) bool {
	if !equalStatus(a, b) || len(a.Steps) != len(b.Steps) {
		return false
	}
	for i := range a.Steps {
		x, y := a.Steps[i], b.Steps[i]
		if x.Name != y.Name || x.Phase != y.Phase || x.Reason != y.Reason || x.Message != y.Message ||
			x.JobName != y.JobName || x.PodName != y.PodName || x.RunName != y.RunName ||
			!equalInt(x.ExitCode, y.ExitCode) || x.Attempts != y.Attempts ||
			!equalTime(x.StartTime, y.StartTime) || !equalTime(x.CompletionTime, y.CompletionTime) ||
			!maps.Equal(x.Outputs, y.Outputs) {
			return false
		}
	}
	return true
}
