package controller

import (
	"strings"
	"testing"
	"time"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/executor"
)

func oneAtATime(policy tfv1.RunConcurrencyPolicy, keys ...string) *tfv1.Runbook {
	rb := runbook()
	rb.Spec.Concurrency = &tfv1.Concurrency{Policy: policy, KeyParams: keys}
	return rb
}

func TestForbidFailsASecondRun(t *testing.T) {
	e, s := newStepsEnv(t, oneAtATime(tfv1.RunsForbid),
		newRun("a", map[string]string{"service": "api"}, time.Unix(1, 0)),
		newRun("b", map[string]string{"service": "web"}, time.Unix(2, 0)))
	e.reconcile("a")
	e.reconcile("b")
	b := e.run("b")
	if b.Status.Phase != tfv1.RunFailed || b.Status.Reason != tfv1.ReasonBusy || !strings.Contains(b.Status.Message, "run a") {
		t.Fatalf("b = %+v", b.Status)
	}
	if len(s.started) != 1 {
		t.Errorf("started %d steps", len(s.started))
	}
}

func TestQueueRunsInOrder(t *testing.T) {
	e, s := newStepsEnv(t, oneAtATime(tfv1.RunsQueue),
		newRun("a", map[string]string{"service": "api"}, time.Unix(1, 0)),
		newRun("b", map[string]string{"service": "api"}, time.Unix(2, 0)),
		newRun("c", map[string]string{"service": "api"}, time.Unix(3, 0)))
	// c is looked at first, but a and b came before it
	e.reconcile("c")
	if got := e.run("c").Status.Message; !strings.Contains(got, "waiting for run a") {
		t.Fatalf("c: %q", got)
	}
	e.reconcile("a")
	e.reconcile("b")
	if got := e.run("b").Status.Message; !strings.Contains(got, "waiting for run a") {
		t.Fatalf("b: %q", got)
	}
	if len(s.started) != 1 {
		t.Fatalf("started %d", len(s.started))
	}

	s.outcome[MainStep] = ok(nil)
	e.reconcile("a")
	if e.run("a").Status.Phase != tfv1.RunSucceeded {
		t.Fatal("a did not finish")
	}
	e.reconcile("c")
	if got := e.run("c").Status.Message; !strings.Contains(got, "waiting for run b") {
		t.Fatalf("c after a: %q", got)
	}
	delete(s.outcome, MainStep)
	e.reconcile("b")
	if !started(e.run("b")) {
		t.Fatalf("b did not start: %+v", e.run("b").Status)
	}
}

func TestKeyParamsLetOtherValuesRun(t *testing.T) {
	e, s := newStepsEnv(t, oneAtATime(tfv1.RunsForbid, "service"),
		newRun("a", map[string]string{"service": "api"}, time.Unix(1, 0)),
		newRun("b", map[string]string{"service": "web"}, time.Unix(2, 0)),
		newRun("c", map[string]string{"service": "api"}, time.Unix(3, 0)))
	e.reconcile("a")
	e.reconcile("b")
	e.reconcile("c")
	if len(s.started) != 2 || e.run("c").Status.Reason != tfv1.ReasonBusy {
		t.Fatalf("started %d, c = %+v", len(s.started), e.run("c").Status)
	}
}

func TestRunsWaitingForApprovalDoNotHoldTheQueue(t *testing.T) {
	rb := oneAtATime(tfv1.RunsQueue)
	rb.Spec.Approval = &tfv1.ApprovalPolicy{Required: true}
	older := newRun("a", map[string]string{"service": "api"}, time.Unix(1, 0))
	older.Status.Phase = tfv1.RunAwaitingApproval
	newer := newRun("b", map[string]string{"service": "api"}, time.Unix(2, 0))
	newer.Spec.Approval = &tfv1.Decision{Approved: true, By: "bob"}
	e, s := newStepsEnv(t, rb, older, newer)
	e.reconcile("b")
	if len(s.started) != 1 || s.started[0].JobName != executor.JobName("b") {
		t.Fatalf("started %+v, b = %+v", s.started, e.run("b").Status)
	}
}
