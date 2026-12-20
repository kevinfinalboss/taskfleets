package web

import (
	"encoding/json"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/config"
)

// accessWorld has a runbook at the root of ops, one in ops' secrets folder,
// and a guarded one in platform's database/backups folder, each with a run.
func accessWorld(t *testing.T) *harness {
	secret := runbook()
	secret.Name = "rotate-keys"
	secret.Spec.Folder = "secrets"
	backup := runbook()
	backup.Name, backup.Namespace, backup.Spec.Folder = "backup", "platform", "database/backups"
	backup.Spec.Approval = &tfv1.ApprovalPolicy{Required: true}
	run := func(ns, name, rb, by string, phase tfv1.RunPhase) *tfv1.Run {
		return &tfv1.Run{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
			Spec:       tfv1.RunSpec{RunbookRef: rb, Params: map[string]string{"who": "x"}, RequestedBy: by},
			Status:     tfv1.RunStatus{Phase: phase},
		}
	}
	nightly := &tfv1.Schedule{
		ObjectMeta: metav1.ObjectMeta{Name: "nightly", Namespace: "platform"},
		Spec:       tfv1.ScheduleSpec{RunbookRef: "backup", Cron: "0 3 * * *"},
	}
	access := &config.Config{Grants: []config.Grant{
		{Project: "platform", Folder: "database", Role: config.RoleOperator, Groups: []string{"dba"}},
		{Project: "platform", Folder: "database/backups", Role: config.RoleAdmin, Groups: []string{"dba"}},
		{Project: "ops", Folder: "secrets", Role: config.RoleNone, Users: []string{"ana"}},
	}}
	return newHarnessWithAccess(t, false, access,
		runbook(), secret, backup, nightly,
		run("ops", "hello-1", "hello", "ana", tfv1.RunSucceeded),
		run("ops", "rotate-1", "rotate-keys", "otto", tfv1.RunRunning),
		run("platform", "backup-1", "backup", "otto", tfv1.RunAwaitingApproval),
	)
}

func names[T any](t *testing.T, body string, key func(T) string) []string {
	t.Helper()
	var items []T
	if err := json.Unmarshal([]byte(body), &items); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	out := []string{}
	for _, it := range items {
		out = append(out, key(it))
	}
	return out
}

func TestGrantsLimitWhatAUserSees(t *testing.T) {
	h := accessWorld(t)
	h.loginAs("nina", "nina-password")

	_, body := h.do("GET", "/api/runbooks", "")
	if got := names(t, body, func(r RunbookSummary) string { return r.Namespace + "/" + r.Name }); strings.Join(got, ",") != "platform/backup" {
		t.Errorf("runbooks = %v", got)
	}
	_, body = h.do("GET", "/api/projects", "")
	if got := names(t, body, func(p Project) string { return p.Namespace }); strings.Join(got, ",") != "platform" {
		t.Errorf("projects = %v", got)
	}
	_, body = h.do("GET", "/api/runs", "")
	if got := names(t, body, func(r RunSummary) string { return r.Name }); strings.Join(got, ",") != "backup-1" {
		t.Errorf("runs = %v", got)
	}
	// what nina may not see looks like it does not exist
	for _, path := range []string{"/api/runbooks/ops/hello", "/api/runs/ops/hello-1", "/api/runs/ops/hello-1/logs"} {
		if res, _ := h.do("GET", path, ""); res.StatusCode != 404 {
			t.Errorf("GET %s = %d, want 404", path, res.StatusCode)
		}
	}
	if res, _ := h.do("POST", "/api/runs/ops/rotate-1/cancel", `{}`); res.StatusCode != 404 {
		t.Errorf("cancel elsewhere = %d, want 404", res.StatusCode)
	}

	// admin of database/backups: decides, manages the schedule and runs it
	_, body = h.do("GET", "/api/approvals", "")
	if !strings.Contains(body, `"name":"backup-1"`) || !strings.Contains(body, `"canApprove":true`) {
		t.Errorf("approvals = %s", body)
	}
	if res, body := h.do("POST", "/api/runs/platform/backup-1/approve", `{}`); res.StatusCode != 204 {
		t.Errorf("approve = %d %s", res.StatusCode, body)
	}
	_, body = h.do("GET", "/api/schedules", "")
	if !strings.Contains(body, `"name":"nightly"`) || !strings.Contains(body, `"canManage":true`) {
		t.Errorf("schedules = %s", body)
	}
	if res, _ := h.do("POST", "/api/schedules/platform/nightly/suspend", `{}`); res.StatusCode != 204 {
		t.Errorf("suspend = %d", res.StatusCode)
	}
	if res, body := h.do("POST", "/api/runbooks/platform/backup/runs", `{"params":{"who":"x"}}`); res.StatusCode != 201 {
		t.Errorf("run = %d %s", res.StatusCode, body)
	}
}

func TestAGrantCanTakeAFolderAway(t *testing.T) {
	h := accessWorld(t)
	h.loginAs("ana", "ana-password") // operator everywhere but ops/secrets

	_, body := h.do("GET", "/api/runbooks", "")
	got := names(t, body, func(r RunbookSummary) string { return r.Namespace + "/" + r.Name })
	if strings.Join(got, ",") != "ops/hello,platform/backup" {
		t.Errorf("runbooks = %v", got)
	}
	if res, _ := h.do("POST", "/api/runbooks/ops/rotate-keys/runs", `{"params":{"who":"x"}}`); res.StatusCode != 404 {
		t.Errorf("run hidden runbook = %d, want 404", res.StatusCode)
	}
	if res, _ := h.do("GET", "/api/runs/ops/rotate-1", ""); res.StatusCode != 404 {
		t.Errorf("hidden run = %d, want 404", res.StatusCode)
	}
	if res, _ := h.do("POST", "/api/runbooks/ops/hello/runs", `{"params":{"who":"x"}}`); res.StatusCode != 201 {
		t.Errorf("run hello = %d", res.StatusCode)
	}
	// an operator, not an admin, in platform: sees the approval but cannot decide
	_, body = h.do("GET", "/api/approvals", "")
	if !strings.Contains(body, `"canApprove":false`) {
		t.Errorf("approvals = %s", body)
	}
	if res, _ := h.do("POST", "/api/schedules/platform/nightly/suspend", `{}`); res.StatusCode != 403 {
		t.Errorf("suspend = %d, want 403", res.StatusCode)
	}
}
