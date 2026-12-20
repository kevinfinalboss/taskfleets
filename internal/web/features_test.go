package web

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/config"
	"github.com/kevinfinalboss/taskfleets/internal/tokens"
)

func secretRunbook() *tfv1.Runbook {
	rb := runbook()
	rb.Spec.Params = append(rb.Spec.Params,
		tfv1.Param{Name: "password", Type: tfv1.ParamSecret, Required: true},
		tfv1.Param{Name: "otp", Type: tfv1.ParamSecret})
	return rb
}

func (h *harness) runs() []tfv1.Run {
	h.t.Helper()
	var list tfv1.RunList
	if err := h.c.List(h.t.Context(), &list); err != nil {
		h.t.Fatal(err)
	}
	return list.Items
}

func TestSecretParamsGoToASecretOwnedByTheRun(t *testing.T) {
	h := newHarness(t, false, secretRunbook())
	h.login()
	res, body := h.do("POST", "/api/runbooks/ops/hello/runs", `{"params":{"who":"x"},"secretParams":{"password":"hunter2","otp":""}}`)
	if res.StatusCode != 201 {
		t.Fatalf("start: %d %s", res.StatusCode, body)
	}
	runs := h.runs()
	if len(runs) != 1 {
		t.Fatalf("runs = %d", len(runs))
	}
	run := runs[0]
	sp := run.Spec.SecretParams
	if sp == nil || sp.SecretName != run.Name+"-params" || strings.Join(sp.Names, ",") != "password" {
		t.Fatalf("secretParams = %+v", sp)
	}
	if raw, _ := json.Marshal(run); strings.Contains(string(raw), "hunter2") {
		t.Fatal("the secret value is in the run")
	}
	var sec corev1.Secret
	if err := h.c.Get(t.Context(), client.ObjectKey{Namespace: "ops", Name: sp.SecretName}, &sec); err != nil {
		t.Fatal(err)
	}
	if string(sec.Data["password"]) != "hunter2" || len(sec.Data) != 1 {
		t.Errorf("secret data = %v", sec.Data)
	}
	if len(sec.OwnerReferences) != 1 || sec.OwnerReferences[0].Name != run.Name {
		t.Errorf("owner = %+v", sec.OwnerReferences)
	}

	_, body = h.do("GET", "/api/runs/ops/"+run.Name, "")
	var detail RunDetail
	_ = json.Unmarshal([]byte(body), &detail)
	if detail.CanRerun || strings.Join(detail.SecretParams, ",") != "password" {
		t.Errorf("detail = %s", body)
	}
	if res, body := h.do("POST", "/api/runs/ops/"+run.Name+"/rerun", `{}`); res.StatusCode != 409 {
		t.Errorf("rerun: %d %s", res.StatusCode, body)
	}
}

func TestSecretParamsAreChecked(t *testing.T) {
	h := newHarness(t, false, secretRunbook())
	h.login()
	res, body := h.do("POST", "/api/runbooks/ops/hello/runs", `{"params":{"who":"x","password":"plain"},"secretParams":{"nope":"1"}}`)
	if res.StatusCode != 422 {
		t.Fatalf("got %d %s", res.StatusCode, body)
	}
	for _, want := range []string{"password is a secret param", "password is required", "nope is not a secret param"} {
		if !strings.Contains(body, want) {
			t.Errorf("%q not in %s", want, body)
		}
	}
	if len(h.runs()) != 0 {
		t.Error("a run was created")
	}
}

func TestStepsThatRunOtherRunbooksNeedThatRole(t *testing.T) {
	parent := runbook()
	parent.Spec.Script = nil
	parent.Spec.Folder = "apps"
	parent.Spec.Steps = []tfv1.Step{{Name: "drop", Runbook: "drop-db"}}
	child := &tfv1.Runbook{
		ObjectMeta: metav1.ObjectMeta{Name: "drop-db", Namespace: "ops"},
		Spec:       tfv1.RunbookSpec{Folder: "dba", Script: new("true")},
	}
	access := &config.Config{Grants: []config.Grant{
		{Project: "ops", Folder: "dba", Role: config.RoleViewer, Users: []string{"ana"}},
	}}
	h := newHarnessWithAccess(t, false, access, parent, child)
	h.loginAs("ana", "ana-password")
	res, body := h.do("POST", "/api/runbooks/ops/hello/runs", `{"params":{"who":"x"}}`)
	if res.StatusCode != 403 || !strings.Contains(body, "drop-db, which your role cannot run") {
		t.Fatalf("got %d %s", res.StatusCode, body)
	}
	h.loginAs("bob", "bob-password")
	if res, body := h.do("POST", "/api/runbooks/ops/hello/runs", `{"params":{"who":"x"}}`); res.StatusCode != 201 {
		t.Fatalf("admin: %d %s", res.StatusCode, body)
	}
}

func TestAPITokens(t *testing.T) {
	h := newHarness(t, false, runbook())
	h.loginAs("ana", "ana-password")
	res, body := h.do("POST", "/api/tokens", `{"name":"ci"}`)
	if res.StatusCode != 201 {
		t.Fatalf("create: %d %s", res.StatusCode, body)
	}
	var created NewTokenResponse
	_ = json.Unmarshal([]byte(body), &created)
	if !strings.HasPrefix(created.Token, tokens.Prefix) {
		t.Fatalf("token = %q", created.Token)
	}
	var sec corev1.Secret
	_ = h.c.Get(t.Context(), client.ObjectKey{Namespace: "taskfleets", Name: TokensSecret}, &sec)
	if strings.Contains(string(sec.Data[created.ID]), created.Token) {
		t.Fatal("the token itself is stored")
	}

	// the token works without a session, as ana
	h.jar = nil
	auth := []string{"Authorization", "Bearer " + created.Token}
	res, body = h.do("POST", "/api/runbooks/ops/hello/runs", `{"params":{"who":"x"}}`, auth...)
	if res.StatusCode != 201 {
		t.Fatalf("run with token: %d %s", res.StatusCode, body)
	}
	if by := h.runs()[0].Spec.RequestedBy; by != "ana" {
		t.Errorf("requested by %q", by)
	}
	// but cannot make more tokens
	if res, _ := h.do("POST", "/api/tokens", `{"name":"more"}`, auth...); res.StatusCode != 403 {
		t.Errorf("token made a token: %d", res.StatusCode)
	}
	if res, _ := h.do("GET", "/api/runs", "", "Authorization", "Bearer tft_000000000000_"+strings.Repeat("0", 48)); res.StatusCode != 401 {
		t.Errorf("wrong token: %d", res.StatusCode)
	}

	// others do not see it; revoking it stops it
	h.loginAs("otto", "otto-password")
	_, body = h.do("GET", "/api/tokens", "")
	if body != "[]\n" {
		t.Errorf("otto sees %s", body)
	}
	if res, _ := h.do("DELETE", "/api/tokens/"+created.ID, ""); res.StatusCode != 404 {
		t.Errorf("otto deleted ana's token: %d", res.StatusCode)
	}
	h.loginAs("ana", "ana-password")
	if res, _ := h.do("DELETE", "/api/tokens/"+created.ID, ""); res.StatusCode != 204 {
		t.Errorf("delete: %d", res.StatusCode)
	}
	h.jar = nil
	if res, _ := h.do("GET", "/api/runs", "", auth...); res.StatusCode != 401 {
		t.Errorf("revoked token works: %d", res.StatusCode)
	}
}

const alertBody = `{"status":"firing","alerts":[
 {"status":"firing","labels":{"deployment":"web","namespace":"apps"}},
 {"status":"resolved","labels":{"deployment":"db","namespace":"apps"}},
 {"status":"firing","labels":{"deployment":"api","namespace":"apps"}}]}`

func hook(token string) *tfv1.Webhook {
	return &tfv1.Webhook{
		ObjectMeta: metav1.ObjectMeta{Name: "alerts", Namespace: "ops"},
		Spec: tfv1.WebhookSpec{
			RunbookRef: "hello",
			ForEach:    `{.alerts[?(@.status=="firing")]}`,
			Params:     []tfv1.WebhookParam{{Name: "who", From: "{.labels.deployment}"}},
			TokenHash:  tokens.Hash(token),
		},
	}
}

func TestWebhookStartsARunPerItem(t *testing.T) {
	h := newHarness(t, false, runbook(), hook("tok"))
	res, body := h.do("POST", "/hooks/ops/alerts", alertBody, "Authorization", "Bearer tok")
	if res.StatusCode != 202 {
		t.Fatalf("call: %d %s", res.StatusCode, body)
	}
	var got []string
	for _, run := range h.runs() {
		got = append(got, run.Spec.Params["who"])
		if run.Labels[LabelWebhook] != "alerts" || run.Spec.RequestedBy != "webhook:alerts" {
			t.Errorf("run %s: labels %v by %q", run.Name, run.Labels, run.Spec.RequestedBy)
		}
	}
	if strings.Join(sorted(got), ",") != "api,web" {
		t.Errorf("runs for %v", got)
	}
	var wh tfv1.Webhook
	_ = h.c.Get(t.Context(), client.ObjectKey{Namespace: "ops", Name: "alerts"}, &wh)
	if wh.Status.LastCallTime == nil || wh.Status.LastRunName == "" {
		t.Errorf("status = %+v", wh.Status)
	}

	// the same alerts again: the runs are still going, so nothing starts
	res, body = h.do("POST", "/hooks/ops/alerts?token=tok", alertBody)
	if res.StatusCode != 200 || !strings.Contains(body, "still going") || len(h.runs()) != 2 {
		t.Errorf("again: %d %s, %d runs", res.StatusCode, body, len(h.runs()))
	}
}

func TestWebhookRefusesWrongTokens(t *testing.T) {
	h := newHarness(t, false, runbook(), hook("tok"))
	for _, c := range []struct{ path, auth string }{
		{"/hooks/ops/alerts", "Bearer nope"},
		{"/hooks/ops/alerts", ""},
		{"/hooks/ops/missing", "Bearer tok"},
	} {
		res, body := h.do("POST", c.path, alertBody, "Authorization", c.auth)
		if res.StatusCode != 401 || !strings.Contains(body, "unknown webhook or wrong token") {
			t.Errorf("%s %q: %d %s", c.path, c.auth, res.StatusCode, body)
		}
	}
	if len(h.runs()) != 0 {
		t.Error("a run started")
	}
}

func TestWebhookReportsBadParams(t *testing.T) {
	wh := hook("tok")
	wh.Spec.ForEach = ""
	h := newHarness(t, false, runbook(), wh)
	res, body := h.do("POST", "/hooks/ops/alerts", `{}`, "Authorization", "Bearer tok")
	if res.StatusCode != 422 || !strings.Contains(body, "who is required") {
		t.Errorf("got %d %s", res.StatusCode, body)
	}
}

func TestWebhookTokenFromTheUI(t *testing.T) {
	wh := hook("old")
	h := newHarness(t, false, runbook(), wh)
	h.loginAs("ana", "ana-password")
	if res, _ := h.do("POST", "/api/webhooks/ops/alerts/token", `{}`); res.StatusCode != 403 {
		t.Errorf("operator made a token: %d", res.StatusCode)
	}
	h.loginAs("bob", "bob-password")
	res, body := h.do("POST", "/api/webhooks/ops/alerts/token", `{}`)
	var tr TokenResponse
	_ = json.Unmarshal([]byte(body), &tr)
	if res.StatusCode != 200 || !tr.Applied || tr.Token == "" {
		t.Fatalf("got %d %s", res.StatusCode, body)
	}
	h.jar = nil
	if res, _ := h.do("POST", "/hooks/ops/alerts", alertBody, "Authorization", "Bearer old"); res.StatusCode != 401 {
		t.Errorf("old token still works: %d", res.StatusCode)
	}
	if res, body := h.do("POST", "/hooks/ops/alerts", alertBody, "Authorization", "Bearer "+tr.Token); res.StatusCode != 202 {
		t.Errorf("new token: %d %s", res.StatusCode, body)
	}
}

func sorted(s []string) []string {
	return slices.Sorted(slices.Values(s))
}

func TestForbidRefusesASecondRunUpFront(t *testing.T) {
	rb := runbook()
	rb.Spec.Concurrency = &tfv1.Concurrency{Policy: tfv1.RunsForbid}
	going := &tfv1.Run{
		ObjectMeta: metav1.ObjectMeta{Name: "hello-1", Namespace: "ops"},
		Spec:       tfv1.RunSpec{RunbookRef: "hello", Params: map[string]string{"who": "a"}},
		Status:     tfv1.RunStatus{Phase: tfv1.RunRunning, JobName: "hello-1"},
	}
	h := newHarness(t, false, rb, going)
	h.login()
	res, body := h.do("POST", "/api/runbooks/ops/hello/runs", `{"params":{"who":"b"}}`)
	if res.StatusCode != 409 || !strings.Contains(body, "hello-1") {
		t.Fatalf("got %d %s", res.StatusCode, body)
	}
}

type fakeLister struct {
	calls []string
	names map[string][]string // namespace -> names
}

func (f *fakeLister) Names(_ context.Context, sa string, gvr schema.GroupVersionResource, ns, sel string) ([]string, error) {
	f.calls = append(f.calls, sa+" "+gvr.String()+" "+ns+" "+sel)
	if n, ok := f.names[ns]; ok {
		return n, nil
	}
	return nil, errors.New("forbidden")
}

func pickerRunbook() *tfv1.Runbook {
	rb := runbook()
	rb.Spec.ServiceAccountName = "restarter"
	rb.Spec.Params = []tfv1.Param{
		{Name: "namespace", Type: tfv1.ParamChoice, Choices: []string{"apps", "db"}, Required: true},
		{Name: "deployment", Type: tfv1.ParamChoice, Required: true, ChoicesFrom: &tfv1.ChoicesFrom{
			Kubernetes: &tfv1.KubernetesChoices{APIVersion: "apps/v1", Resource: "deployments", Namespace: "$(params.namespace)"},
		}},
	}
	return rb
}

func TestDynamicChoices(t *testing.T) {
	h := newHarness(t, false, pickerRunbook())
	lister := &fakeLister{names: map[string][]string{"apps": {"api", "web"}}}
	h.server.Choices = lister
	h.login()

	_, body := h.do("GET", "/api/runbooks/ops/hello/params/deployment/choices", "")
	if !strings.Contains(body, `"waiting":"namespace"`) {
		t.Errorf("without a namespace: %s", body)
	}
	res, body := h.do("GET", "/api/runbooks/ops/hello/params/deployment/choices?namespace=apps", "")
	if res.StatusCode != 200 || !strings.Contains(body, `"choices":["api","web"]`) {
		t.Fatalf("choices: %d %s", res.StatusCode, body)
	}
	if lister.calls[0] != "ops/restarter apps/v1, Resource=deployments apps " {
		t.Errorf("listed %q", lister.calls[0])
	}
	if res, _ := h.do("GET", "/api/runbooks/ops/hello/params/deployment/choices?namespace=db", ""); res.StatusCode != 502 {
		t.Errorf("forbidden namespace: %d", res.StatusCode)
	}

	res, body = h.do("POST", "/api/runbooks/ops/hello/runs", `{"params":{"namespace":"apps","deployment":"evil"}}`)
	if res.StatusCode != 422 || !strings.Contains(body, `is not one of the choices`) {
		t.Errorf("bad value: %d %s", res.StatusCode, body)
	}
	if res, body := h.do("POST", "/api/runbooks/ops/hello/runs", `{"params":{"namespace":"apps","deployment":"web"}}`); res.StatusCode != 201 {
		t.Errorf("good value: %d %s", res.StatusCode, body)
	}
}
