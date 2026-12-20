/*
Copyright 2026 Kevin Gomes.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"slices"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/executor"
	"github.com/kevinfinalboss/taskfleets/internal/params"
)

// Notifier tells people about runs; *notify.Notifier is the real one.
type Notifier interface {
	Notify(runbook *tfv1.Runbook, run *tfv1.Run)
}

// RunReconciler drives each Run from creation to a final phase.
type RunReconciler struct {
	client.Client
	Scheme   *runtime.Scheme
	Executor executor.Executor

	// PollInterval re-checks unfinished runs. Job events already wake the
	// reconciler; this covers pod details and demo runs, which have none.
	PollInterval time.Duration

	// Now is the clock; tests replace it.
	Now func() time.Time

	// Recorder writes Kubernetes Events on runs, the audit trail that
	// `kubectl describe run` shows. Optional.
	Recorder events.EventRecorder

	// Notifier sends messages for runbooks that ask for them. Optional.
	Notifier Notifier
}

// +kubebuilder:rbac:groups=taskfleets.com,resources=runs,verbs=get;list;watch;update;patch;delete
// +kubebuilder:rbac:groups=taskfleets.com,resources=runs/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=taskfleets.com,resources=runbooks,verbs=get;list;watch
// +kubebuilder:rbac:groups=taskfleets.com,resources=runbooks/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=batch,resources=jobs,verbs=get;list;watch;create;delete
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile moves a run one step forward.
func (r *RunReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var run tfv1.Run
	if err := r.Get(ctx, req.NamespacedName, &run); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	var runbook tfv1.Runbook
	err := r.Get(ctx, client.ObjectKey{Namespace: run.Namespace, Name: run.Spec.RunbookRef}, &runbook)

	if run.Status.Phase.Finished() {
		// the runbook may still show an older phase if updating it failed
		// after the run was saved as finished
		if err != nil {
			return ctrl.Result{}, client.IgnoreNotFound(err)
		}
		return ctrl.Result{}, r.recordLastRun(ctx, &runbook, &run)
	}

	if apierrors.IsNotFound(err) {
		return ctrl.Result{}, r.finish(ctx, &run, nil, tfv1.ReasonRunbookNotFound,
			"runbook "+run.Spec.RunbookRef+" does not exist in this namespace")
	}
	if err != nil {
		return ctrl.Result{}, err
	}

	if err := r.adopt(ctx, &run, &runbook); err != nil {
		return ctrl.Result{}, err
	}

	if run.Status.JobName == "" {
		return r.start(ctx, &run, &runbook)
	}

	if c := run.Spec.Cancel; c != nil {
		if err := r.Executor.Cancel(ctx, &run); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, r.finish(ctx, &run, &runbook, tfv1.ReasonCancelled, "cancelled by "+c.By)
	}

	before := run.Status.Phase
	obs, err := r.Executor.Observe(ctx, &run)
	if err != nil {
		return ctrl.Result{}, err
	}
	if changed := apply(&run.Status, obs); changed {
		if err := r.Status().Update(ctx, &run); err != nil {
			return ctrl.Result{}, err
		}
		if run.Status.Phase != before {
			r.transitioned(&run, &runbook)
		}
		if err := r.recordLastRun(ctx, &runbook, &run); err != nil {
			return ctrl.Result{}, err
		}
	}
	if run.Status.Phase.Finished() {
		log.Info("run finished", "phase", run.Status.Phase, "reason", run.Status.Reason)
		return ctrl.Result{}, r.prune(ctx, &runbook)
	}
	return ctrl.Result{RequeueAfter: r.PollInterval}, nil
}

// start runs the checks that come before a run starts: its params, a cancel
// request, and the approval the runbook may need. Then it starts it.
func (r *RunReconciler) start(ctx context.Context, run *tfv1.Run, runbook *tfv1.Runbook) (ctrl.Result, error) {
	resolved, err := params.Resolve(runbook.Spec.Params, run.Spec.Params)
	if err != nil {
		return ctrl.Result{}, r.finish(ctx, run, runbook, tfv1.ReasonInvalidParams, err.Error())
	}
	if c := run.Spec.Cancel; c != nil {
		return ctrl.Result{}, r.finish(ctx, run, runbook, tfv1.ReasonCancelled, "cancelled by "+c.By+" before it started")
	}

	if policy := runbook.Spec.Approval; policy != nil && policy.Required {
		d := run.Spec.Approval
		switch {
		case d == nil:
			if run.Status.Phase == tfv1.RunAwaitingApproval {
				// a change to the run, such as a decision, wakes us up
				return ctrl.Result{}, nil
			}
			run.Status.Phase = tfv1.RunAwaitingApproval
			run.Status.Message = "waiting for someone to approve or reject it"
			if err := r.Status().Update(ctx, run); err != nil {
				return ctrl.Result{}, err
			}
			r.transitioned(run, runbook)
			return ctrl.Result{}, r.recordLastRun(ctx, runbook, run)
		case !d.Approved:
			r.decided(run, d)
			msg := "rejected by " + d.By
			if d.Comment != "" {
				msg += ": " + d.Comment
			}
			return ctrl.Result{}, r.finish(ctx, run, runbook, tfv1.ReasonRejected, msg)
		default:
			r.decided(run, d)
		}
	}

	name, err := r.Executor.Start(ctx, run, runbook, params.Env(resolved))
	if err != nil {
		return ctrl.Result{}, err
	}
	run.Status.JobName = name
	run.Status.Phase = tfv1.RunPending
	run.Status.Message = "waiting for the pod to start"
	if err := r.Status().Update(ctx, run); err != nil {
		return ctrl.Result{}, err
	}
	r.event(run, corev1.EventTypeNormal, "Started", "Start", "started job %s", name)
	logf.FromContext(ctx).Info("run started", "runbook", runbook.Name, "job", name)
	return ctrl.Result{RequeueAfter: r.PollInterval}, r.recordLastRun(ctx, runbook, run)
}

// decided records the approval decision, once: a decided run leaves the
// AwaitingApproval phase in the same reconcile.
func (r *RunReconciler) decided(run *tfv1.Run, d *tfv1.Decision) {
	if run.Status.Phase != tfv1.RunAwaitingApproval {
		return
	}
	waited := d.At.Sub(run.CreationTimestamp.Time).Seconds()
	approvalWait.WithLabelValues(run.Namespace, run.Spec.RunbookRef, boolLabel(d.Approved)).Observe(max(waited, 0))
	if d.Approved {
		r.event(run, corev1.EventTypeNormal, "Approved", "Approve", "approved by %s", d.By)
	} else {
		r.event(run, corev1.EventTypeWarning, "Rejected", "Reject", "rejected by %s", d.By)
	}
}

// transitioned reacts to a run reaching a new phase: an event, metrics and
// notifications.
func (r *RunReconciler) transitioned(run *tfv1.Run, runbook *tfv1.Runbook) {
	switch run.Status.Phase {
	case tfv1.RunAwaitingApproval:
		r.event(run, corev1.EventTypeNormal, "AwaitingApproval", "Hold", "%s", run.Status.Message)
	case tfv1.RunSucceeded:
		r.event(run, corev1.EventTypeNormal, "Succeeded", "Finish", "%s", run.Status.Message)
	case tfv1.RunFailed:
		r.event(run, corev1.EventTypeWarning, "Failed", "Finish", "%s: %s", run.Status.Reason, run.Status.Message)
	}
	if run.Status.Phase.Finished() {
		recordFinished(run)
	}
	if r.Notifier != nil && runbook != nil {
		r.Notifier.Notify(runbook, run)
	}
}

func (r *RunReconciler) event(run *tfv1.Run, kind, reason, action, note string, args ...any) {
	if r.Recorder != nil {
		r.Recorder.Eventf(run, nil, kind, reason, action, note, args...)
	}
}

func boolLabel(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// adopt labels the run with its runbook and makes the runbook its owner, so
// runs can be listed per runbook and go away when the runbook is deleted.
func (r *RunReconciler) adopt(ctx context.Context, run *tfv1.Run, runbook *tfv1.Runbook) error {
	if run.Labels[executor.LabelRunbook] == runbook.Name && metav1.IsControlledBy(run, runbook) {
		return nil
	}
	patch := client.MergeFrom(run.DeepCopy())
	if run.Labels == nil {
		run.Labels = map[string]string{}
	}
	run.Labels[executor.LabelRunbook] = runbook.Name
	run.Labels[executor.LabelManagedBy] = executor.ManagedBy
	if err := controllerutil.SetControllerReference(runbook, run, r.Scheme); err != nil {
		return err
	}
	return r.Patch(ctx, run, patch)
}

// apply copies an observation into the status and reports whether it changed.
func apply(status *tfv1.RunStatus, obs executor.Observation) bool {
	before := status.DeepCopy()
	status.Phase = obs.Phase
	status.Reason = obs.Reason
	status.Message = obs.Message
	if obs.PodName != "" {
		status.PodName = obs.PodName
	}
	if obs.ExitCode != nil {
		status.ExitCode = obs.ExitCode
	}
	if obs.StartTime != nil {
		status.StartTime = obs.StartTime
	}
	if obs.CompletionTime != nil {
		status.CompletionTime = obs.CompletionTime
	}
	return !equalStatus(before, status)
}

func equalStatus(a, b *tfv1.RunStatus) bool {
	return a.Phase == b.Phase && a.Reason == b.Reason && a.Message == b.Message &&
		a.PodName == b.PodName && equalInt(a.ExitCode, b.ExitCode) &&
		equalTime(a.StartTime, b.StartTime) && equalTime(a.CompletionTime, b.CompletionTime)
}

func equalInt(a, b *int32) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func equalTime(a, b *metav1.Time) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && a.Equal(b))
}

// finish fails a run without waiting for its pod: problems found up front,
// rejections and cancellations.
func (r *RunReconciler) finish(ctx context.Context, run *tfv1.Run, runbook *tfv1.Runbook, reason, message string) error {
	now := metav1.NewTime(r.Now())
	run.Status.Phase = tfv1.RunFailed
	run.Status.Reason = reason
	run.Status.Message = message
	run.Status.CompletionTime = &now
	if err := r.Status().Update(ctx, run); err != nil {
		return err
	}
	logf.FromContext(ctx).Info("run ended early", "reason", reason, "message", message)
	r.transitioned(run, runbook)
	if runbook == nil {
		return nil
	}
	if err := r.recordLastRun(ctx, runbook, run); err != nil {
		return err
	}
	return r.prune(ctx, runbook)
}

// recordLastRun shows the newest run's phase on the runbook.
func (r *RunReconciler) recordLastRun(ctx context.Context, runbook *tfv1.Runbook, run *tfv1.Run) error {
	if runbook.Status.LastRunName != "" && runbook.Status.LastRunName != run.Name {
		var last tfv1.Run
		err := r.Get(ctx, client.ObjectKey{Namespace: run.Namespace, Name: runbook.Status.LastRunName}, &last)
		if err == nil && last.CreationTimestamp.After(run.CreationTimestamp.Time) {
			return nil
		}
		if err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	if runbook.Status.LastRunName == run.Name && runbook.Status.LastRunPhase == run.Status.Phase {
		return nil
	}
	// a merge patch carries no resource version, so runs finishing at the
	// same time do not conflict over the runbook
	patch := client.MergeFrom(runbook.DeepCopy())
	runbook.Status.LastRunName = run.Name
	runbook.Status.LastRunPhase = run.Status.Phase
	return r.Status().Patch(ctx, runbook, patch)
}

// prune deletes the oldest finished runs beyond the runbook's history limit.
func (r *RunReconciler) prune(ctx context.Context, runbook *tfv1.Runbook) error {
	limit := int(runbook.Spec.HistoryLimit)
	if limit <= 0 {
		limit = 20
	}
	var runs tfv1.RunList
	if err := r.List(ctx, &runs,
		client.InNamespace(runbook.Namespace),
		client.MatchingLabels{executor.LabelRunbook: runbook.Name},
	); err != nil {
		return err
	}
	var finished []tfv1.Run
	for _, run := range runs.Items {
		// the run the runbook shows as its last one is always kept
		if run.Status.Phase.Finished() && run.Name != runbook.Status.LastRunName {
			finished = append(finished, run)
		}
	}
	if runbook.Status.LastRunName != "" {
		limit--
	}
	if len(finished) <= limit {
		return nil
	}
	// newest first
	slices.SortFunc(finished, func(a, b tfv1.Run) int {
		return b.CreationTimestamp.Compare(a.CreationTimestamp.Time)
	})
	for i := limit; i < len(finished); i++ {
		if err := r.Delete(ctx, &finished[i], client.PropagationPolicy(metav1.DeletePropagationBackground)); client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	return nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *RunReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.Now == nil {
		r.Now = time.Now
	}
	if r.PollInterval == 0 {
		r.PollInterval = 5 * time.Second
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(&tfv1.Run{}).
		Owns(&batchv1.Job{}).
		Named("run").
		Complete(r)
}
