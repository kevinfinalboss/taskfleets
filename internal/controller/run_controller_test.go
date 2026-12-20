package controller

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/executor"
)

type env struct {
	t     *testing.T
	ctx   context.Context
	c     client.Client
	r     *RunReconciler
	demo  *executor.DemoExecutor
	clock time.Time
}

func newEnv(t *testing.T, objs ...client.Object) *env {
	t.Helper()
	s := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := tfv1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).
		WithStatusSubresource(&tfv1.Run{}, &tfv1.Runbook{}).Build()
	e := &env{t: t, ctx: context.Background(), c: c, clock: time.Unix(1_700_000_000, 0)}
	e.demo = executor.NewDemoExecutor()
	e.demo.Now = func() time.Time { return e.clock }
	e.r = &RunReconciler{
		Client: c, Scheme: s, Executor: e.demo,
		PollInterval: time.Second,
		Now:          func() time.Time { return e.clock },
	}
	return e
}

func (e *env) reconcile(name string) ctrl.Result {
	e.t.Helper()
	res, err := e.r.Reconcile(e.ctx, ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "ops", Name: name}})
	if err != nil {
		e.t.Fatalf("reconcile %s: %v", name, err)
	}
	return res
}

func (e *env) run(name string) *tfv1.Run {
	e.t.Helper()
	var r tfv1.Run
	if err := e.c.Get(e.ctx, types.NamespacedName{Namespace: "ops", Name: name}, &r); err != nil {
		e.t.Fatal(err)
	}
	return &r
}

func runbook() *tfv1.Runbook {
	return &tfv1.Runbook{
		ObjectMeta: metav1.ObjectMeta{Name: "restart", Namespace: "ops", UID: "rb-uid"},
		Spec: tfv1.RunbookSpec{
			Script:       new("echo restarting $TF_PARAM_SERVICE"),
			Params:       []tfv1.Param{{Name: "service", Type: tfv1.ParamString, Required: true}},
			HistoryLimit: 2,
		},
	}
}

func newRun(name string, params map[string]string, created time.Time) *tfv1.Run {
	return &tfv1.Run{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ops", CreationTimestamp: metav1.NewTime(created)},
		Spec:       tfv1.RunSpec{RunbookRef: "restart", Params: params},
	}
}

// demo runs named like this succeed; the outcome comes from a hash of the name
func succeedingName(t *testing.T, prefix string) string {
	t.Helper()
	d := executor.NewDemoExecutor()
	start := time.Unix(0, 0)
	for i := range 50 {
		name := fmt.Sprintf("%s-%d", prefix, i)
		d.Now = func() time.Time { return start }
		run := newRun(name, nil, start)
		_ = d.Start(context.Background(), run, executor.Step{Name: "main", JobName: executor.JobName(name)})
		d.Now = func() time.Time { return start.Add(time.Minute) }
		if obs, _ := d.Observe(context.Background(), run, executor.JobName(name)); obs.Phase == tfv1.RunSucceeded {
			return name
		}
	}
	t.Fatal("no succeeding demo name found")
	return ""
}

func TestRunGoesFromStartToSuccess(t *testing.T) {
	name := succeedingName(t, "ok")
	e := newEnv(t, runbook(), newRun(name, map[string]string{"service": "jellyfin"}, time.Unix(1, 0)))

	if res := e.reconcile(name); res.RequeueAfter == 0 {
		t.Error("an unfinished run must be checked again")
	}
	r := e.run(name)
	if r.Status.Phase != tfv1.RunPending || r.Status.JobName == "" {
		t.Fatalf("after start: %+v", r.Status)
	}
	if r.Labels[executor.LabelRunbook] != "restart" || !metav1.IsControlledBy(r, runbook()) {
		t.Error("the run must be labeled with and owned by its runbook")
	}

	e.clock = e.clock.Add(1500 * time.Millisecond)
	e.reconcile(name)
	if got := e.run(name).Status.Phase; got != tfv1.RunRunning {
		t.Fatalf("phase = %s, want Running", got)
	}

	e.clock = e.clock.Add(time.Minute)
	if res := e.reconcile(name); res.RequeueAfter != 0 {
		t.Error("a finished run must not be checked again")
	}
	r = e.run(name)
	if r.Status.Phase != tfv1.RunSucceeded || *r.Status.ExitCode != 0 || r.Status.CompletionTime == nil {
		t.Fatalf("final status: %+v", r.Status)
	}

	var rb tfv1.Runbook
	_ = e.c.Get(e.ctx, types.NamespacedName{Namespace: "ops", Name: "restart"}, &rb)
	if rb.Status.LastRunName != name || rb.Status.LastRunPhase != tfv1.RunSucceeded {
		t.Errorf("runbook status = %+v", rb.Status)
	}
}

func TestInvalidParamsFailBeforeStarting(t *testing.T) {
	e := newEnv(t, runbook(), newRun("bad", map[string]string{"nope": "x"}, time.Unix(1, 0)))
	e.reconcile("bad")
	r := e.run("bad")
	if r.Status.Phase != tfv1.RunFailed || r.Status.Reason != tfv1.ReasonInvalidParams || r.Status.JobName != "" {
		t.Fatalf("status = %+v", r.Status)
	}
	for _, want := range []string{"service is required", "nope is not a parameter"} {
		if !strings.Contains(r.Status.Message, want) {
			t.Errorf("message %q does not mention %q", r.Status.Message, want)
		}
	}
}

func TestMissingRunbookFailsTheRun(t *testing.T) {
	e := newEnv(t, newRun("orphan", nil, time.Unix(1, 0)))
	e.reconcile("orphan")
	r := e.run("orphan")
	if r.Status.Phase != tfv1.RunFailed || r.Status.Reason != tfv1.ReasonRunbookNotFound {
		t.Fatalf("status = %+v", r.Status)
	}
}

func TestFinishedRunsBeyondHistoryLimitArePruned(t *testing.T) {
	objs := []client.Object{runbook()}
	for i := range 3 {
		old := newRun(fmt.Sprintf("old-%d", i), nil, time.Unix(int64(10+i), 0))
		old.Labels = map[string]string{executor.LabelRunbook: "restart"}
		old.Status = tfv1.RunStatus{Phase: tfv1.RunSucceeded}
		objs = append(objs, old)
	}
	objs = append(objs, newRun("bad", nil, time.Unix(100, 0)))
	e := newEnv(t, objs...)

	e.reconcile("bad") // fails on params, finishes, then prunes

	var runs tfv1.RunList
	if err := e.c.List(e.ctx, &runs); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range runs.Items {
		names = append(names, r.Name)
	}
	got := strings.Join(names, ",")
	if len(runs.Items) != 2 || !strings.Contains(got, "bad") || !strings.Contains(got, "old-2") {
		t.Errorf("kept %s, want the two newest (bad, old-2)", got)
	}
}

func TestFinishedRunIsLeftAlone(t *testing.T) {
	done := newRun("done", nil, time.Unix(1, 0))
	done.Status = tfv1.RunStatus{Phase: tfv1.RunFailed, Reason: tfv1.ReasonTimeout}
	e := newEnv(t, runbook(), done)
	e.reconcile("done")
	if r := e.run("done"); r.Status.Reason != tfv1.ReasonTimeout || r.Status.JobName != "" {
		t.Errorf("a finished run must not change: %+v", r.Status)
	}
}

func TestFinishedRunFixesAStaleRunbookStatus(t *testing.T) {
	rb := runbook()
	rb.Status = tfv1.RunbookStatus{LastRunName: "done", LastRunPhase: tfv1.RunPending}
	done := newRun("done", nil, time.Unix(1, 0))
	done.Status = tfv1.RunStatus{Phase: tfv1.RunFailed, Reason: tfv1.ReasonTimeout}
	e := newEnv(t, rb, done)

	e.reconcile("done")

	var got tfv1.Runbook
	_ = e.c.Get(e.ctx, types.NamespacedName{Namespace: "ops", Name: "restart"}, &got)
	if got.Status.LastRunPhase != tfv1.RunFailed {
		t.Errorf("runbook still shows %s for its last run, want Failed", got.Status.LastRunPhase)
	}
}

func TestOlderRunDoesNotOverwriteNewerOnRunbook(t *testing.T) {
	rb := runbook()
	rb.Status = tfv1.RunbookStatus{LastRunName: "newer", LastRunPhase: tfv1.RunRunning}
	newer := newRun("newer", nil, time.Unix(50, 0))
	older := newRun("older", nil, time.Unix(10, 0))
	older.Status = tfv1.RunStatus{Phase: tfv1.RunFailed}
	e := newEnv(t, rb, newer, older)

	e.reconcile("older")

	var got tfv1.Runbook
	_ = e.c.Get(e.ctx, types.NamespacedName{Namespace: "ops", Name: "restart"}, &got)
	if got.Status.LastRunName != "newer" {
		t.Errorf("last run = %s, want newer", got.Status.LastRunName)
	}
}

func TestPruneKeepsTheRunbooksLastRun(t *testing.T) {
	rb := runbook()
	rb.Spec.HistoryLimit = 1
	rb.Status = tfv1.RunbookStatus{LastRunName: "oldest", LastRunPhase: tfv1.RunSucceeded}
	objs := []client.Object{rb}
	for i, name := range []string{"oldest", "middle", "newest"} {
		r := newRun(name, nil, time.Unix(int64(10+i), 0))
		r.Labels = map[string]string{executor.LabelRunbook: "restart"}
		r.Status = tfv1.RunStatus{Phase: tfv1.RunSucceeded}
		objs = append(objs, r)
	}
	e := newEnv(t, objs...)

	if err := e.r.prune(e.ctx, rb); err != nil {
		t.Fatal(err)
	}
	var runs tfv1.RunList
	_ = e.c.List(e.ctx, &runs)
	if len(runs.Items) != 1 || runs.Items[0].Name != "oldest" {
		var names []string
		for _, r := range runs.Items {
			names = append(names, r.Name)
		}
		t.Errorf("kept %v, want only the runbook's last run (oldest)", names)
	}
}
