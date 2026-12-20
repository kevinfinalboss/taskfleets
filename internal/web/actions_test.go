package web

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/config"
)

var testUsers = func() []config.User {
	hash := func(pw string) string {
		h, _ := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.MinCost)
		return string(h)
	}
	return []config.User{
		{Name: "ana", PasswordHash: hash("ana-password"), Role: config.RoleOperator},
		{Name: "bob", PasswordHash: hash("bob-password"), Role: config.RoleAdmin},
		{Name: "vera", PasswordHash: hash("vera-password"), Role: config.RoleViewer},
		{Name: "otto", PasswordHash: hash("otto-password"), Role: config.RoleOperator},
		{Name: "nina", PasswordHash: hash("nina-password"), Role: config.RoleNone, Groups: []string{"dba"}},
	}
}()

func guarded() *tfv1.Runbook {
	rb := runbook()
	rb.Name = "deploy"
	rb.Spec.Approval = &tfv1.ApprovalPolicy{Required: true, Approvers: []string{"otto"}}
	return rb
}

func waiting(name, by string) *tfv1.Run {
	return &tfv1.Run{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ops"},
		Spec:       tfv1.RunSpec{RunbookRef: "deploy", Params: map[string]string{"who": "x"}, RequestedBy: by},
		Status:     tfv1.RunStatus{Phase: tfv1.RunAwaitingApproval},
	}
}

func (h *harness) get(name string) *tfv1.Run {
	h.t.Helper()
	var run tfv1.Run
	if err := h.c.Get(context.Background(), client.ObjectKey{Namespace: "ops", Name: name}, &run); err != nil {
		h.t.Fatal(err)
	}
	return &run
}

func TestConfiguredUsersLogInWithTheirRole(t *testing.T) {
	h := newHarness(t, false)
	h.loginAs("vera", "vera-password")
	_, body := h.do("GET", "/api/me", "")
	if !strings.Contains(body, `"role":"viewer"`) {
		t.Fatalf("me = %s", body)
	}
	res, _ := h.do("POST", "/api/login", `{"username":"vera","password":"ana-password"}`)
	if res.StatusCode != 401 {
		t.Errorf("another user's password must not work: %d", res.StatusCode)
	}
	res, _ = h.do("POST", "/api/login", `{"username":"nobody","password":"x"}`)
	if res.StatusCode != 401 {
		t.Errorf("unknown user: %d", res.StatusCode)
	}
}

func TestViewersCannotRun(t *testing.T) {
	h := newHarness(t, false, runbook())
	h.loginAs("vera", "vera-password")
	res, _ := h.do("POST", "/api/runbooks/ops/hello/runs", `{"params":{"who":"x"}}`)
	if res.StatusCode != 403 {
		t.Errorf("got %d, want 403", res.StatusCode)
	}
	_, body := h.do("GET", "/api/runbooks/ops/hello", "")
	if !strings.Contains(body, `"canRun":false`) {
		t.Errorf("the UI must know: %s", body)
	}
}

func TestNobodyApprovesTheirOwnRun(t *testing.T) {
	h := newHarness(t, false, guarded(), waiting("deploy-1", "bob"))
	h.loginAs("bob", "bob-password")
	res, body := h.do("POST", "/api/runs/ops/deploy-1/approve", `{}`)
	if res.StatusCode != 403 || !strings.Contains(body, "you asked for") {
		t.Fatalf("got %d %s", res.StatusCode, body)
	}
	if h.get("deploy-1").Spec.Approval != nil {
		t.Error("the run must stay undecided")
	}
}

func TestOperatorsApproveOnlyWhenListed(t *testing.T) {
	h := newHarness(t, false, guarded(), waiting("deploy-1", "bob"))
	h.loginAs("ana", "ana-password")
	if res, _ := h.do("POST", "/api/runs/ops/deploy-1/approve", `{}`); res.StatusCode != 403 {
		t.Errorf("unlisted operator approved: %d", res.StatusCode)
	}
	h.loginAs("otto", "otto-password")
	if res, body := h.do("POST", "/api/runs/ops/deploy-1/approve", `{"comment":"go"}`); res.StatusCode != 204 {
		t.Fatalf("listed approver: %d %s", res.StatusCode, body)
	}
	d := h.get("deploy-1").Spec.Approval
	if d == nil || !d.Approved || d.By != "otto" || d.Comment != "go" {
		t.Errorf("decision = %+v", d)
	}
}

func TestRejectingNeedsAReason(t *testing.T) {
	h := newHarness(t, false, guarded(), waiting("deploy-1", "ana"))
	h.loginAs("bob", "bob-password")
	if res, _ := h.do("POST", "/api/runs/ops/deploy-1/reject", `{"comment":"  "}`); res.StatusCode != 400 {
		t.Errorf("blank reason: %d", res.StatusCode)
	}
	if res, _ := h.do("POST", "/api/runs/ops/deploy-1/reject", `{"comment":"not on a friday"}`); res.StatusCode != 204 {
		t.Fatalf("reject: %d", res.StatusCode)
	}
	if d := h.get("deploy-1").Spec.Approval; d == nil || d.Approved {
		t.Errorf("decision = %+v", d)
	}
	// and the decision is final
	if res, _ := h.do("POST", "/api/runs/ops/deploy-1/approve", `{}`); res.StatusCode != 403 {
		t.Errorf("second decision: %d", res.StatusCode)
	}
}

func TestApprovalsListShowsWhoCanDecide(t *testing.T) {
	h := newHarness(t, false, guarded(), waiting("deploy-1", "ana"), waiting("deploy-2", "bob"))
	h.loginAs("bob", "bob-password")
	_, body := h.do("GET", "/api/approvals", "")
	var list []Approval
	_ = json.Unmarshal([]byte(body), &list)
	if len(list) != 2 {
		t.Fatalf("approvals = %s", body)
	}
	got := map[string]bool{}
	for _, a := range list {
		got[a.Name] = a.CanApprove
	}
	if !got["deploy-1"] || got["deploy-2"] {
		t.Errorf("canApprove = %v", got)
	}
}

func TestOperatorsCancelOnlyTheirOwnRuns(t *testing.T) {
	mine := waiting("deploy-1", "ana")
	theirs := waiting("deploy-2", "otto")
	h := newHarness(t, false, guarded(), mine, theirs)
	h.loginAs("ana", "ana-password")
	if res, _ := h.do("POST", "/api/runs/ops/deploy-2/cancel", `{}`); res.StatusCode != 403 {
		t.Errorf("cancelled someone else's run: %d", res.StatusCode)
	}
	if res, _ := h.do("POST", "/api/runs/ops/deploy-1/cancel", `{}`); res.StatusCode != 204 {
		t.Fatalf("own run: %d", res.StatusCode)
	}
	if c := h.get("deploy-1").Spec.Cancel; c == nil || c.By != "ana" {
		t.Errorf("cancel = %+v", c)
	}
	// admins cancel anything
	h.loginAs("bob", "bob-password")
	if res, _ := h.do("POST", "/api/runs/ops/deploy-2/cancel", `{}`); res.StatusCode != 204 {
		t.Errorf("admin cancel: %d", res.StatusCode)
	}
	if c := h.get("deploy-2").Spec.Cancel; c == nil || c.By != "bob" {
		t.Errorf("cancel = %+v", c)
	}
}

func TestFinishedRunsCannotBeCancelled(t *testing.T) {
	done := waiting("deploy-1", "bob")
	done.Status.Phase = tfv1.RunSucceeded
	h := newHarness(t, false, guarded(), done)
	h.loginAs("bob", "bob-password")
	if res, _ := h.do("POST", "/api/runs/ops/deploy-1/cancel", `{}`); res.StatusCode != 403 {
		t.Errorf("got %d", res.StatusCode)
	}
}

func TestOnlyAdminsPauseSchedules(t *testing.T) {
	sc := &tfv1.Schedule{
		ObjectMeta: metav1.ObjectMeta{Name: "nightly", Namespace: "ops"},
		Spec:       tfv1.ScheduleSpec{RunbookRef: "hello", Cron: "0 3 * * *"},
	}
	h := newHarness(t, false, runbook(), sc)
	h.loginAs("ana", "ana-password")
	if res, _ := h.do("POST", "/api/schedules/ops/nightly/suspend", ""); res.StatusCode != 403 {
		t.Errorf("operator paused a schedule: %d", res.StatusCode)
	}
	h.loginAs("bob", "bob-password")
	if res, _ := h.do("POST", "/api/schedules/ops/nightly/suspend", ""); res.StatusCode != 204 {
		t.Fatalf("admin: %d", res.StatusCode)
	}
	var got tfv1.Schedule
	_ = h.c.Get(context.Background(), client.ObjectKeyFromObject(sc), &got)
	if !got.Spec.Suspend {
		t.Error("schedule not suspended")
	}
	_, body := h.do("GET", "/api/runbooks/ops/hello", "")
	if !strings.Contains(body, `"name":"nightly"`) {
		t.Errorf("runbook page must list its schedules: %s", body)
	}
}

func TestDemoVisitorsMayApproveTheirOwnRuns(t *testing.T) {
	h := newHarness(t, true, guarded(), waiting("deploy-1", visitor))
	if res, body := h.do("POST", "/api/runs/ops/deploy-1/approve", `{}`); res.StatusCode != 204 {
		t.Fatalf("got %d %s", res.StatusCode, body)
	}
}
