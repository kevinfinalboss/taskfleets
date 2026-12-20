package controller

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/executor"
)

type recordingNotifier struct {
	mu     sync.Mutex
	phases []tfv1.RunPhase
}

func (n *recordingNotifier) Notify(_ *tfv1.Runbook, run *tfv1.Run) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.phases = append(n.phases, run.Status.Phase)
}

func guardedRunbook() *tfv1.Runbook {
	rb := runbook()
	rb.Spec.Approval = &tfv1.ApprovalPolicy{Required: true}
	return rb
}

func (e *env) patchRun(name string, change func(*tfv1.Run)) {
	e.t.Helper()
	run := e.run(name)
	change(run)
	if err := e.c.Update(e.ctx, run); err != nil {
		e.t.Fatal(err)
	}
}

func TestRunWaitsForApprovalThenStarts(t *testing.T) {
	name := succeedingName(t, "deploy")
	e := newEnv(t, guardedRunbook(), newRun(name, map[string]string{"service": "api"}, time.Unix(1_700_000_000, 0)))
	n := &recordingNotifier{}
	rec := events.NewFakeRecorder(10)
	e.r.Notifier, e.r.Recorder = n, rec

	if res := e.reconcile(name); res.RequeueAfter != 0 {
		t.Errorf("a held run needs no polling, got %v", res.RequeueAfter)
	}
	run := e.run(name)
	if run.Status.Phase != tfv1.RunAwaitingApproval || run.Status.JobName != "" {
		t.Fatalf("status = %+v", run.Status)
	}
	// nothing happens until someone decides
	e.reconcile(name)
	if len(n.phases) != 1 || n.phases[0] != tfv1.RunAwaitingApproval {
		t.Errorf("notified %v, want one AwaitingApproval", n.phases)
	}

	e.patchRun(name, func(r *tfv1.Run) {
		r.Spec.Approval = &tfv1.Decision{Approved: true, By: "bob", At: metav1.NewTime(e.clock)}
	})
	e.reconcile(name)
	if run := e.run(name); run.Status.Phase != tfv1.RunPending || run.Status.JobName == "" {
		t.Fatalf("approved run did not start: %+v", run.Status)
	}
	e.clock = e.clock.Add(time.Minute)
	e.reconcile(name)
	if run := e.run(name); run.Status.Phase != tfv1.RunSucceeded {
		t.Fatalf("phase = %s", run.Status.Phase)
	}
	if got := drain(rec); !contains(got, "Approved") || !contains(got, "Started") || !contains(got, "Succeeded") {
		t.Errorf("events = %v", got)
	}
}

func TestRejectedRunNeverStarts(t *testing.T) {
	e := newEnv(t, guardedRunbook(), newRun("deploy-1", map[string]string{"service": "api"}, time.Unix(1_700_000_000, 0)))
	e.reconcile("deploy-1")
	e.patchRun("deploy-1", func(r *tfv1.Run) {
		r.Spec.Approval = &tfv1.Decision{Approved: false, By: "bob", At: metav1.NewTime(e.clock), Comment: "not today"}
	})
	e.reconcile("deploy-1")
	run := e.run("deploy-1")
	if run.Status.Phase != tfv1.RunFailed || run.Status.Reason != tfv1.ReasonRejected || run.Status.JobName != "" {
		t.Fatalf("status = %+v", run.Status)
	}
	if run.Status.Message != "rejected by bob: not today" {
		t.Errorf("message = %q", run.Status.Message)
	}
}

func TestCancelWhileWaitingForApproval(t *testing.T) {
	e := newEnv(t, guardedRunbook(), newRun("deploy-1", map[string]string{"service": "api"}, time.Unix(1_700_000_000, 0)))
	e.reconcile("deploy-1")
	e.patchRun("deploy-1", func(r *tfv1.Run) {
		r.Spec.Cancel = &tfv1.CancelRequest{By: "ana", At: metav1.NewTime(e.clock)}
	})
	e.reconcile("deploy-1")
	run := e.run("deploy-1")
	if run.Status.Reason != tfv1.ReasonCancelled || run.Status.Message != "cancelled by ana before it started" {
		t.Fatalf("status = %+v", run.Status)
	}
}

func TestCancelARunningRun(t *testing.T) {
	name := succeedingName(t, "restart")
	e := newEnv(t, runbook(), newRun(name, map[string]string{"service": "api"}, time.Unix(1_700_000_000, 0)))
	e.reconcile(name)
	if e.run(name).Status.JobName == "" {
		t.Fatal("run did not start")
	}
	e.patchRun(name, func(r *tfv1.Run) {
		r.Spec.Cancel = &tfv1.CancelRequest{By: "ana", At: metav1.NewTime(e.clock)}
	})
	e.reconcile(name)
	run := e.run(name)
	if run.Status.Phase != tfv1.RunFailed || run.Status.Reason != tfv1.ReasonCancelled {
		t.Fatalf("status = %+v", run.Status)
	}
	if lines := e.demo.Logs(run, executor.JobName(name)); len(lines) != 0 {
		t.Errorf("the simulated run should be gone, has %d lines", len(lines))
	}
}

func TestFinishedRunsAreNotifiedOnce(t *testing.T) {
	name := succeedingName(t, "restart")
	e := newEnv(t, runbook(), newRun(name, map[string]string{"service": "api"}, time.Unix(1_700_000_000, 0)))
	n := &recordingNotifier{}
	e.r.Notifier = n
	e.reconcile(name)
	e.clock = e.clock.Add(time.Minute)
	e.reconcile(name)
	e.reconcile(name)
	e.reconcile(name)
	if len(n.phases) != 1 || n.phases[0] != tfv1.RunSucceeded {
		t.Errorf("notified %v, want one Succeeded", n.phases)
	}
}

func drain(rec *events.FakeRecorder) []string {
	var out []string
	for {
		select {
		case e := <-rec.Events:
			out = append(out, e)
		default:
			return out
		}
	}
}

func contains(evs []string, reason string) bool {
	return slices.ContainsFunc(evs, func(e string) bool { return strings.Contains(e, reason) })
}

// ---------- schedules ----------

type schedEnv struct {
	t     *testing.T
	c     client.Client
	r     *ScheduleReconciler
	clock time.Time
}

func newSchedEnv(t *testing.T, objs ...client.Object) *schedEnv {
	t.Helper()
	s := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(s)
	_ = tfv1.AddToScheme(s)
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).
		WithStatusSubresource(&tfv1.Run{}, &tfv1.Schedule{}).Build()
	e := &schedEnv{t: t, c: c}
	e.r = &ScheduleReconciler{Client: c, Now: func() time.Time { return e.clock }}
	return e
}

func (e *schedEnv) reconcile() (ctrl.Result, *tfv1.Schedule) {
	e.t.Helper()
	key := types.NamespacedName{Namespace: "ops", Name: "nightly"}
	res, err := e.r.Reconcile(e.t.Context(), ctrl.Request{NamespacedName: key})
	if err != nil {
		e.t.Fatal(err)
	}
	var s tfv1.Schedule
	if err := e.c.Get(e.t.Context(), key, &s); err != nil {
		e.t.Fatal(err)
	}
	return res, &s
}

func (e *schedEnv) runs() []tfv1.Run {
	var list tfv1.RunList
	_ = e.c.List(e.t.Context(), &list)
	return list.Items
}

func schedule(cron string, created time.Time) *tfv1.Schedule {
	return &tfv1.Schedule{
		ObjectMeta: metav1.ObjectMeta{Name: "nightly", Namespace: "ops", CreationTimestamp: metav1.NewTime(created)},
		Spec: tfv1.ScheduleSpec{
			RunbookRef: "restart", Cron: cron, Params: map[string]string{"service": "api"},
			ConcurrencyPolicy: tfv1.ConcurrencyForbid, StartingDeadlineSeconds: 300,
		},
	}
}

var base = time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)

func TestScheduleWaitsForItsTime(t *testing.T) {
	e := newSchedEnv(t, schedule("0 3 * * *", base))
	e.clock = base.Add(10 * time.Minute)
	res, s := e.reconcile()
	if len(e.runs()) != 0 {
		t.Fatal("ran before its time")
	}
	want := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	if !s.Status.NextScheduleTime.Equal(&metav1.Time{Time: want}) {
		t.Errorf("next = %v, want %v", s.Status.NextScheduleTime, want)
	}
	if res.RequeueAfter < 49*time.Minute || res.RequeueAfter > 51*time.Minute {
		t.Errorf("requeue after %v", res.RequeueAfter)
	}
}

func TestScheduleStartsAPreApprovedRunOnce(t *testing.T) {
	e := newSchedEnv(t, schedule("0 3 * * *", base))
	e.clock = time.Date(2026, 12, 20, 3, 0, 1, 0, time.UTC)
	_, s := e.reconcile()
	runs := e.runs()
	if len(runs) != 1 {
		t.Fatalf("got %d runs", len(runs))
	}
	r := runs[0]
	if r.Spec.RequestedBy != "schedule/nightly" || r.Spec.Approval == nil || !r.Spec.Approval.Approved ||
		r.Labels[LabelSchedule] != "nightly" || r.Spec.Params["service"] != "api" {
		t.Errorf("run = %+v", r)
	}
	if s.Status.LastRunName != r.Name {
		t.Errorf("lastRunName = %q", s.Status.LastRunName)
	}
	// a second reconcile in the same minute starts nothing new
	e.clock = e.clock.Add(20 * time.Second)
	e.reconcile()
	if n := len(e.runs()); n != 1 {
		t.Errorf("got %d runs", n)
	}
}

func TestScheduleSkipsWhileThePreviousRunIsGoing(t *testing.T) {
	e := newSchedEnv(t, schedule("*/5 * * * *", base))
	e.clock = base.Add(5*time.Minute + time.Second)
	e.reconcile()
	e.clock = base.Add(10*time.Minute + time.Second)
	_, s := e.reconcile()
	if n := len(e.runs()); n != 1 {
		t.Fatalf("got %d runs, want the second skipped", n)
	}
	if !strings.Contains(s.Status.Message, "still going") {
		t.Errorf("message = %q", s.Status.Message)
	}
}

func TestScheduleAllowsOverlapWhenAsked(t *testing.T) {
	sc := schedule("*/5 * * * *", base)
	sc.Spec.ConcurrencyPolicy = tfv1.ConcurrencyAllow
	e := newSchedEnv(t, sc)
	e.clock = base.Add(5*time.Minute + time.Second)
	e.reconcile()
	e.clock = base.Add(10*time.Minute + time.Second)
	e.reconcile()
	if n := len(e.runs()); n != 2 {
		t.Fatalf("got %d runs", n)
	}
}

func TestScheduleSkipsRunsMissedLongAgo(t *testing.T) {
	e := newSchedEnv(t, schedule("0 3 * * *", base))
	// taskfleets was down from 03:00 to 04:00; the deadline is 5 minutes
	e.clock = time.Date(2026, 12, 20, 4, 0, 0, 0, time.UTC)
	e.reconcile()
	if n := len(e.runs()); n != 0 {
		t.Errorf("ran a run missed an hour ago")
	}
}

func TestScheduleHonoursTheTimeZone(t *testing.T) {
	sc := schedule("0 3 * * *", base)
	sc.Spec.TimeZone = "America/Sao_Paulo"
	e := newSchedEnv(t, sc)
	e.clock = base
	_, s := e.reconcile()
	// 03:00 in São Paulo is 06:00 UTC
	want := time.Date(2026, 12, 20, 6, 0, 0, 0, time.UTC)
	if !s.Status.NextScheduleTime.Time.Equal(want) {
		t.Errorf("next = %v, want %v", s.Status.NextScheduleTime.UTC(), want)
	}
}

func TestInvalidOrSuspendedSchedulesSayWhy(t *testing.T) {
	sc := schedule("every day", base)
	e := newSchedEnv(t, sc)
	e.clock = base
	res, s := e.reconcile()
	if !strings.Contains(s.Status.Message, "invalid cron") || s.Status.NextScheduleTime != nil || res.RequeueAfter != 0 {
		t.Errorf("status = %+v, requeue %v", s.Status, res.RequeueAfter)
	}

	sc2 := schedule("* * * * *", base)
	sc2.Spec.Suspend = true
	e2 := newSchedEnv(t, sc2)
	e2.clock = base.Add(time.Hour)
	_, s2 := e2.reconcile()
	if s2.Status.Message != "suspended" || len(e2.runs()) != 0 {
		t.Errorf("suspended schedule: %+v", s2.Status)
	}
}
