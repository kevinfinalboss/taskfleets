package web

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
)

const newHookYAML = `apiVersion: taskfleets.com/v1alpha1
kind: Webhook
metadata:
  name: deploys
spec:
  runbookRef: hello
  params:
    - name: who
      from: "{.repository}"
`

func saveBody(yaml string) string {
	b, _ := json.Marshal(SaveRequest{YAML: yaml})
	return string(b)
}

func (h *harness) webhook(name string) *tfv1.Webhook {
	var wh tfv1.Webhook
	if err := h.c.Get(context.Background(), client.ObjectKey{Namespace: "ops", Name: name}, &wh); err != nil {
		return nil
	}
	return &wh
}

func TestWebhooksCanBeMadeAndChangedInTheUI(t *testing.T) {
	h := newHarness(t, false, runbook(), hook("old-token"))

	h.loginAs("ana", "ana-password") // operator
	if res, _ := h.do("POST", "/api/projects/ops/webhooks", saveBody(newHookYAML)); res.StatusCode != 403 {
		t.Errorf("operator create: %d", res.StatusCode)
	}
	if res, _ := h.do("GET", "/api/webhooks/ops/alerts/source", ""); res.StatusCode != 403 {
		t.Errorf("operator source: %d", res.StatusCode)
	}
	if res, _ := h.do("DELETE", "/api/webhooks/ops/alerts", ""); res.StatusCode != 403 {
		t.Errorf("operator delete: %d", res.StatusCode)
	}

	h.loginAs("bob", "bob-password")
	res, body := h.do("POST", "/api/projects/ops/webhooks", saveBody(newHookYAML))
	if res.StatusCode != 201 || !strings.Contains(body, `"webhook":{"namespace":"ops","name":"deploys"}`) {
		t.Fatalf("create: %d %s", res.StatusCode, body)
	}
	if wh := h.webhook("deploys"); wh == nil || wh.Spec.RunbookRef != "hello" {
		t.Fatalf("created %+v", wh)
	}
	if res, _ := h.do("POST", "/api/projects/ops/webhooks", saveBody(newHookYAML)); res.StatusCode != 409 {
		t.Errorf("create twice: %d", res.StatusCode)
	}
	bad := strings.Replace(newHookYAML, "kind: Webhook", "kind: Runbook", 1)
	if res, _ := h.do("POST", "/api/projects/ops/webhooks", saveBody(bad)); res.StatusCode != 422 {
		t.Errorf("a runbook: %d", res.StatusCode)
	}

	// the editor shows the hash, and a file without one keeps the token
	_, body = h.do("GET", "/api/webhooks/ops/alerts/source", "")
	var src SourceResponse
	_ = json.Unmarshal([]byte(body), &src)
	if !strings.Contains(src.YAML, "tokenHash: sha256:") || strings.Contains(src.YAML, "\nstatus:") {
		t.Fatalf("source: %s", src.YAML)
	}
	edited := strings.Replace(newHookYAML, "name: deploys", "name: alerts", 1)
	if res, body := h.do("PUT", "/api/webhooks/ops/alerts/source", saveBody(edited)); res.StatusCode != 200 {
		t.Fatalf("edit: %d %s", res.StatusCode, body)
	}
	wh := h.webhook("alerts")
	if wh.Spec.ForEach != "" || wh.Spec.TokenHash != hook("old-token").Spec.TokenHash {
		t.Errorf("after edit: %+v", wh.Spec)
	}
	if res, _ := h.do("PUT", "/api/webhooks/ops/alerts/source", saveBody(newHookYAML)); res.StatusCode != 422 {
		t.Errorf("rename: %d", res.StatusCode)
	}

	if res, _ := h.do("POST", "/api/webhooks/ops/alerts/suspend", ""); res.StatusCode != 204 || !h.webhook("alerts").Spec.Suspend {
		t.Errorf("suspend: %d", res.StatusCode)
	}
	if res, _ := h.do("POST", "/api/webhooks/ops/alerts/resume", ""); res.StatusCode != 204 || h.webhook("alerts").Spec.Suspend {
		t.Errorf("resume: %d", res.StatusCode)
	}
	if res, _ := h.do("DELETE", "/api/webhooks/ops/alerts", ""); res.StatusCode != 204 || h.webhook("alerts") != nil {
		t.Errorf("delete: %d", res.StatusCode)
	}
}

func TestWebhooksInGitGoThroughPullRequests(t *testing.T) {
	h, gh := gitWorld(t)
	synced := &tfv1.Webhook{
		ObjectMeta: metav1.ObjectMeta{Name: "hook", Namespace: "ops",
			Labels:      map[string]string{tfv1.LabelGitSource: "main"},
			Annotations: map[string]string{tfv1.AnnotationGitPath: "runbooks/kubernetes/hook.webhook.yaml"}},
		Spec: tfv1.WebhookSpec{RunbookRef: "synced"},
	}
	if err := h.c.Create(context.Background(), synced); err != nil {
		t.Fatal(err)
	}
	h.loginAs("bob", "bob-password")

	file := strings.Replace(newHookYAML, "runbookRef: hello", "runbookRef: synced", 1)
	res, body := h.do("POST", "/api/projects/ops/webhooks", saveBody(file))
	if res.StatusCode != 201 || !strings.Contains(body, "pullRequest") {
		t.Fatalf("create: %d %s", res.StatusCode, body)
	}
	if len(gh.puts) != 1 || !strings.HasSuffix(gh.puts[0], " runbooks/kubernetes/deploys.webhook.yaml ") {
		t.Errorf("puts = %q", gh.puts)
	}
	if h.webhook("deploys") != nil {
		t.Error("created in the cluster too")
	}

	if res, body := h.do("DELETE", "/api/webhooks/ops/hook", ""); res.StatusCode != 409 || !strings.Contains(body, "hook.webhook.yaml") {
		t.Errorf("delete: %d %s", res.StatusCode, body)
	}
	if res, _ := h.do("POST", "/api/webhooks/ops/hook/suspend", ""); res.StatusCode != 409 {
		t.Errorf("suspend: %d", res.StatusCode)
	}
}
