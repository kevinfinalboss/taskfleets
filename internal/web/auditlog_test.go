package web

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/kevinfinalboss/taskfleets/internal/config"
)

// flushAudit writes what the requests so far queued.
func flushAudit(t *testing.T, a *AuditLog) {
	t.Helper()
	var batch []AuditEntry
	for {
		select {
		case e := <-a.ch:
			batch = append(batch, e)
			continue
		default:
		}
		break
	}
	if err := a.append(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
}

func auditHarness(t *testing.T, access *config.Config) *harness {
	h := newHarnessWithAccess(t, false, access, runbook())
	h.server.Audit = NewAuditLog(h.c, h.c, "taskfleets")
	return h
}

func TestAuditKeepsWhatPeopleDid(t *testing.T) {
	h := auditHarness(t, nil)
	h.loginAs("ana", "ana-password")
	h.do("POST", "/api/runbooks/ops/hello/runs", `{"params":{"who":"x"}}`)
	h.jar = nil
	h.do("POST", "/api/login", `{"username":"ana","password":"wrong"}`)
	flushAudit(t, h.server.Audit)

	entries, err := h.server.Audit.Entries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.User+" "+e.Action+" "+e.Outcome)
	}
	if strings.Join(got, ",") != "ana login ok,ana run ok" {
		t.Fatalf("entries = %q", got)
	}

	// readers: bob is an admin, ana an operator
	res, _ := h.do("GET", "/api/audit", "")
	if res.StatusCode != 401 {
		t.Errorf("anonymous: %d", res.StatusCode)
	}
	h.loginAs("ana", "ana-password")
	if res, _ := h.do("GET", "/api/audit", ""); res.StatusCode != 403 {
		t.Errorf("operator: %d", res.StatusCode)
	}
	h.loginAs("bob", "bob-password")
	res, body := h.do("GET", "/api/audit", "")
	var list []AuditEntry
	_ = json.Unmarshal([]byte(body), &list)
	// bob's own login came later, but is not written yet
	if res.StatusCode != 200 || len(list) != 2 || list[0].Action != "run" {
		t.Fatalf("admin: %d %s", res.StatusCode, body)
	}
}

func TestProjectAdminsSeeTheirProjectOnly(t *testing.T) {
	access := &config.Config{Grants: []config.Grant{{Project: "ops", Role: config.RoleAdmin, Users: []string{"vera"}}}}
	h := auditHarness(t, access)
	for _, e := range []AuditEntry{
		{User: "bob", Action: "login", Outcome: "ok"},
		{User: "bob", Action: "run", Target: "ops/hello-1", Outcome: "ok"},
		{User: "bob", Action: "run", Target: "db/backup-1", Outcome: "ok"},
		{User: "bob", Action: "sync", Target: "ops", Outcome: "ok"},
	} {
		h.server.Audit.Record(e)
	}
	flushAudit(t, h.server.Audit)
	h.loginAs("vera", "vera-password")
	_, body := h.do("GET", "/api/audit", "")
	var list []AuditEntry
	_ = json.Unmarshal([]byte(body), &list)
	var targets []string
	for _, e := range list {
		targets = append(targets, e.Target)
	}
	if strings.Join(targets, ",") != "ops,ops/hello-1" {
		t.Fatalf("vera sees %q", targets)
	}
	_, me := h.do("GET", "/api/me", "")
	if !strings.Contains(me, `"audit":true`) {
		t.Errorf("me: %s", me)
	}
}

func TestAuditKeepsTheNewestThatFit(t *testing.T) {
	var all []AuditEntry
	for i := range auditMaxEntries + 10 {
		all = append(all, AuditEntry{Time: time.Unix(int64(i), 0), Action: "run", Target: fmt.Sprintf("ops/r-%d", i), Outcome: "ok"})
	}
	kept := parseAudit(encodeAudit(all))
	if len(kept) != auditMaxEntries || kept[len(kept)-1].Target != all[len(all)-1].Target {
		t.Fatalf("kept %d, last %v", len(kept), kept[len(kept)-1])
	}
	big := strings.Repeat("x", 2000)
	all = all[:1000]
	for i := range all {
		all[i].Details = map[string]string{"why": big}
	}
	if s := encodeAudit(all); len(s) > auditMaxBytes {
		t.Fatalf("%d bytes", len(s))
	}
}

func TestAuditLogStartWritesBatches(t *testing.T) {
	h := auditHarness(t, nil)
	a := h.server.Audit
	a.Every = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = a.Start(ctx); close(done) }()
	a.Record(AuditEntry{User: "bob", Action: "cancel", Target: "ops/r", Outcome: "ok"})
	time.Sleep(50 * time.Millisecond)
	a.Record(AuditEntry{User: "bob", Action: "run", Target: "ops/s", Outcome: "ok"})
	cancel()
	<-done
	var cm corev1.ConfigMap
	if err := h.c.Get(context.Background(), client.ObjectKey{Namespace: "taskfleets", Name: AuditConfigMap}, &cm); err != nil {
		t.Fatal(err)
	}
	if n := len(parseAudit(cm.Data[auditKey])); n != 2 {
		t.Fatalf("%d entries", n)
	}
}
