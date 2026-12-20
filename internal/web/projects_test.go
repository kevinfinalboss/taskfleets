package web

import (
	"encoding/json"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestProjectsAreNamespacesWithRunbooks(t *testing.T) {
	inPlatform := runbook()
	inPlatform.Namespace = "platform"
	inPlatform.Spec.Folder = "database/backups"
	second := runbook()
	second.Name = "bye"
	h := newHarness(t, false,
		runbook(), second, inPlatform,
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "platform", Annotations: map[string]string{
			AnnotationProjectName:        " Platform ",
			AnnotationProjectDescription: "Shared services",
		}}},
		// ops has no annotations, and empty has no runbooks
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ops"}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "empty"}},
	)
	h.login()

	res, body := h.do("GET", "/api/projects", "")
	if res.StatusCode != 200 {
		t.Fatalf("projects: %d %s", res.StatusCode, body)
	}
	var got []Project
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	want := []Project{
		{Namespace: "ops", Name: "ops", Runbooks: 2, CanCreate: true},
		{Namespace: "platform", Name: "Platform", Description: "Shared services", Runbooks: 1, CanCreate: true},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].Namespace != want[i].Namespace || got[i].Name != want[i].Name || got[i].Description != want[i].Description ||
			got[i].Runbooks != want[i].Runbooks || got[i].CanCreate != want[i].CanCreate || got[i].Git != nil {
			t.Errorf("project %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	_, body = h.do("GET", "/api/runbooks", "")
	var rbs []RunbookSummary
	if err := json.Unmarshal([]byte(body), &rbs); err != nil {
		t.Fatal(err)
	}
	for _, rb := range rbs {
		if rb.Namespace == "platform" && rb.Folder != "database/backups" {
			t.Errorf("folder = %q", rb.Folder)
		}
	}
}

func TestProjectsNeedLogin(t *testing.T) {
	h := newHarness(t, false, runbook())
	if res, _ := h.do("GET", "/api/projects", ""); res.StatusCode != 401 {
		t.Errorf("status %d", res.StatusCode)
	}
}
