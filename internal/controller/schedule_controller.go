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
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"github.com/robfig/cron/v3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/executor"
)

// LabelSchedule marks the runs a schedule started.
const LabelSchedule = "taskfleets.com/schedule"

// ScheduleRequester is the requestedBy of runs a schedule starts.
func ScheduleRequester(name string) string { return "schedule/" + name }

// ScheduleReconciler starts runs when schedules are due.
type ScheduleReconciler struct {
	client.Client
	Now func() time.Time
}

// +kubebuilder:rbac:groups=taskfleets.com,resources=schedules,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=taskfleets.com,resources=schedules/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=taskfleets.com,resources=runs,verbs=create

// Reconcile starts the run that is due, if any, and waits for the next one.
func (r *ScheduleReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var s tfv1.Schedule
	if err := r.Get(ctx, req.NamespacedName, &s); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	patch := client.MergeFrom(s.DeepCopy())
	result, err := r.step(ctx, &s)
	if err != nil {
		return ctrl.Result{}, err
	}
	if err := r.Status().Patch(ctx, &s, patch); err != nil {
		return ctrl.Result{}, err
	}
	return result, nil
}

// Parse checks a cron expression and time zone.
func Parse(expr, zone string) (cron.Schedule, *time.Location, error) {
	loc := time.UTC
	if zone != "" {
		l, err := time.LoadLocation(zone)
		if err != nil {
			return nil, nil, fmt.Errorf("unknown time zone %q", zone)
		}
		loc = l
	}
	sched, err := cron.ParseStandard(expr)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid cron expression %q: %w", expr, err)
	}
	return sched, loc, nil
}

func (r *ScheduleReconciler) step(ctx context.Context, s *tfv1.Schedule) (ctrl.Result, error) {
	sched, loc, err := Parse(s.Spec.Cron, s.Spec.TimeZone)
	if err != nil {
		s.Status.Message = err.Error()
		s.Status.NextScheduleTime = nil
		return ctrl.Result{}, nil
	}
	if s.Spec.Suspend {
		s.Status.Message = "suspended"
		s.Status.NextScheduleTime = nil
		return ctrl.Result{}, nil
	}
	if s.Status.Message == "suspended" || s.Status.NextScheduleTime == nil {
		s.Status.Message = ""
	}

	now := r.Now().In(loc)
	deadline := time.Duration(s.Spec.StartingDeadlineSeconds) * time.Second
	if deadline <= 0 {
		deadline = 5 * time.Minute
	}

	// the latest due time that is not yet handled and not too late
	from := s.CreationTimestamp.In(loc)
	if s.Status.LastScheduleTime != nil {
		from = s.Status.LastScheduleTime.In(loc)
	}
	if earliest := now.Add(-deadline); from.Before(earliest) {
		from = earliest
	}
	var due time.Time
	for t := sched.Next(from); !t.After(now); t = sched.Next(t) {
		due = t
	}

	if !due.IsZero() {
		if err := r.fire(ctx, s, due); err != nil {
			return ctrl.Result{}, err
		}
	}

	next := sched.Next(now)
	s.Status.NextScheduleTime = &metav1.Time{Time: next}
	// a little late rather than early, so the next run is due when we wake
	return ctrl.Result{RequeueAfter: next.Sub(now) + 500*time.Millisecond}, nil
}

func (r *ScheduleReconciler) fire(ctx context.Context, s *tfv1.Schedule, due time.Time) error {
	log := logf.FromContext(ctx)
	s.Status.LastScheduleTime = &metav1.Time{Time: due}

	if s.Spec.ConcurrencyPolicy != tfv1.ConcurrencyAllow {
		var runs tfv1.RunList
		if err := r.List(ctx, &runs, client.InNamespace(s.Namespace),
			client.MatchingLabels{LabelSchedule: labelValue(s.Name)}); err != nil {
			return err
		}
		for _, run := range runs.Items {
			if !run.Status.Phase.Finished() {
				s.Status.Message = fmt.Sprintf("skipped the run due at %s: %s is still going",
					due.Format(time.RFC3339), run.Name)
				schedulesFired.WithLabelValues(s.Namespace, s.Name, "skipped").Inc()
				log.Info("scheduled run skipped", "schedule", s.Name, "running", run.Name)
				return nil
			}
		}
	}

	name := fmt.Sprintf("%s-%s", truncateName(s.Name, 40), strconv.FormatInt(due.Unix()/60, 36))
	by := ScheduleRequester(s.Name)
	run := &tfv1.Run{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: s.Namespace,
			Labels: map[string]string{
				LabelSchedule:           labelValue(s.Name),
				executor.LabelRunbook:   labelValue(s.Spec.RunbookRef),
				executor.LabelManagedBy: executor.ManagedBy,
			},
		},
		Spec: tfv1.RunSpec{
			RunbookRef:  s.Spec.RunbookRef,
			Params:      s.Spec.Params,
			RequestedBy: by,
			// a schedule is reviewed when it is applied, so its runs do not
			// wait for approval
			Approval: &tfv1.Decision{Approved: true, By: by, At: metav1.Time{Time: r.Now()}},
		},
	}
	if err := r.Create(ctx, run); err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	s.Status.LastRunName = name
	s.Status.Message = ""
	schedulesFired.WithLabelValues(s.Namespace, s.Name, "started").Inc()
	log.Info("scheduled run started", "schedule", s.Name, "run", name, "due", due)
	return nil
}

// labelValue fits a name into the 63 characters of a label value.
func labelValue(name string) string {
	if len(name) <= 63 {
		return name
	}
	return truncateName(name, 63)
}

func truncateName(name string, n int) string {
	if len(name) <= n {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	return name[:n-9] + "-" + hex.EncodeToString(sum[:4])
}

// SetupWithManager sets up the controller with the Manager.
func (r *ScheduleReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.Now == nil {
		r.Now = time.Now
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(&tfv1.Schedule{}).
		Named("schedule").
		Complete(r)
}
