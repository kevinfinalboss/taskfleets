package web

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/github"
)

type fakeGitHub struct {
	mu       sync.Mutex
	files    map[string]github.File // path -> content at the base branch
	branches []string
	puts     []string // "branch path sha"
	prs      []string // "head -> base: title"
	bodies   []string
}

func (f *fakeGitHub) BranchSHA(context.Context, github.Repo, string) (string, error) {
	return "base-sha", nil
}
func (f *fakeGitHub) CreateBranch(_ context.Context, _ github.Repo, branch, sha string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.branches = append(f.branches, branch+"@"+sha)
	return nil
}
func (f *fakeGitHub) GetFile(_ context.Context, _ github.Repo, path, _ string) (github.File, error) {
	if file, ok := f.files[path]; ok {
		return file, nil
	}
	return github.File{}, github.ErrNotFound
}
func (f *fakeGitHub) PutFile(_ context.Context, _ github.Repo, path, branch, _ string, _ []byte, sha string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.puts = append(f.puts, branch+" "+path+" "+sha)
	return nil
}
func (f *fakeGitHub) OpenPullRequest(_ context.Context, _ github.Repo, head, base, title, body string) (github.PullRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prs = append(f.prs, head+" -> "+base+": "+title)
	f.bodies = append(f.bodies, body)
	return github.PullRequest{Number: 9, Title: title, URL: "https://github.com/acme/rb/pull/9"}, nil
}

const helloFile = `apiVersion: taskfleets.com/v1alpha1
kind: Runbook
metadata:
  name: synced
spec:
  script: echo one
`

func gitWorld(t *testing.T) (*harness, *fakeGitHub) {
	gs := &tfv1.GitSource{
		ObjectMeta: metav1.ObjectMeta{Name: "main", Namespace: "ops"},
		Spec:       tfv1.GitSourceSpec{URL: "https://github.com/acme/rb", Branch: "main", Path: "runbooks"},
		Status:     tfv1.GitSourceStatus{Commit: "c1", PullRequests: []tfv1.PullRequest{{Number: 3, Title: "x", Author: "ana"}}},
	}
	synced := runbook()
	synced.Name = "synced"
	synced.Spec.Folder = "kubernetes"
	synced.Labels = map[string]string{tfv1.LabelGitSource: "main"}
	synced.Annotations = map[string]string{tfv1.AnnotationGitPath: "runbooks/kubernetes/synced.yaml", tfv1.AnnotationGitCommit: "c1"}
	plain := runbook()
	plain.Namespace = "lab"
	gh := &fakeGitHub{files: map[string]github.File{
		"runbooks/kubernetes/synced.yaml": {Content: []byte(helloFile), SHA: "blob1"},
		"runbooks/existing.yaml":          {Content: []byte("x"), SHA: "blob2"},
	}}
	h := newHarnessWithAccess(t, false, nil, gs, synced, plain)
	h.server.GitHub = gh
	return h, gh
}

func TestEditingASyncedRunbookOpensAPullRequest(t *testing.T) {
	h, gh := gitWorld(t)
	h.loginAs("bob", "bob-password") // admin

	_, body := h.do("GET", "/api/runbooks/ops/synced", "")
	if !strings.Contains(body, `"canEdit":true`) || !strings.Contains(body, `"url":"https://github.com/acme/rb/blob/main/runbooks/kubernetes/synced.yaml"`) {
		t.Errorf("detail = %s", body)
	}
	res, body := h.do("GET", "/api/runbooks/ops/synced/source", "")
	var src SourceResponse
	if err := json.Unmarshal([]byte(body), &src); err != nil || res.StatusCode != 200 {
		t.Fatalf("source = %d %s", res.StatusCode, body)
	}
	if src.YAML != helloFile || src.Git == nil || src.Git.SHA != "blob1" {
		t.Fatalf("source = %+v", src)
	}

	edited := strings.Replace(helloFile, "echo one", "echo two", 1)
	save := func(yaml, sha string) (int, string) {
		b, _ := json.Marshal(SaveRequest{YAML: yaml, Message: "Say two", SHA: sha})
		res, body := h.do("PUT", "/api/runbooks/ops/synced/source", string(b))
		return res.StatusCode, body
	}
	if code, body := save(edited, "stale"); code != 409 {
		t.Errorf("stale sha = %d %s", code, body)
	}
	if code, body := save(helloFile, "blob1"); code != 400 {
		t.Errorf("no change = %d %s", code, body)
	}
	evil := edited + "---\napiVersion: rbac.authorization.k8s.io/v1\nkind: ClusterRoleBinding\nmetadata: {name: x}\n"
	if code, body := save(evil, "blob1"); code != 422 || !strings.Contains(body, "only taskfleets.com/v1alpha1") {
		t.Errorf("evil = %d %s", code, body)
	}
	code, body := save(edited, "blob1")
	if code != 201 || !strings.Contains(body, `"url":"https://github.com/acme/rb/pull/9"`) {
		t.Fatalf("save = %d %s", code, body)
	}
	if len(gh.branches) != 1 || !strings.HasPrefix(gh.branches[0], "taskfleets/bob/synced-") || !strings.HasSuffix(gh.branches[0], "@base-sha") {
		t.Errorf("branches = %v", gh.branches)
	}
	if len(gh.puts) != 1 || !strings.HasSuffix(gh.puts[0], " runbooks/kubernetes/synced.yaml blob1") {
		t.Errorf("puts = %v", gh.puts)
	}
	if len(gh.prs) != 1 || !strings.HasSuffix(gh.prs[0], "-> main: Say two") || github.AuthorOf(gh.bodies[0]) != "bob" {
		t.Errorf("prs = %v %v", gh.prs, gh.bodies)
	}
	// the cluster did not change: the pull request has to be merged first
	var rb tfv1.Runbook
	_ = h.c.Get(context.Background(), client.ObjectKey{Namespace: "ops", Name: "synced"}, &rb)
	if *rb.Spec.Script != "echo hi" {
		t.Errorf("script = %q", *rb.Spec.Script)
	}
	// and a sync was asked for, so the pull request shows up
	var gs tfv1.GitSource
	_ = h.c.Get(context.Background(), client.ObjectKey{Namespace: "ops", Name: "main"}, &gs)
	if gs.Annotations[tfv1.AnnotationSyncRequested] == "" {
		t.Error("saving should request a sync")
	}
}

func TestOnlyAdminsEdit(t *testing.T) {
	h, _ := gitWorld(t)
	h.loginAs("ana", "ana-password") // operator
	if res, _ := h.do("GET", "/api/runbooks/ops/synced/source", ""); res.StatusCode != 403 {
		t.Errorf("source = %d", res.StatusCode)
	}
	if res, _ := h.do("PUT", "/api/runbooks/lab/hello/source", `{"yaml":"x"}`); res.StatusCode != 403 {
		t.Errorf("save = %d", res.StatusCode)
	}
	if res, _ := h.do("POST", "/api/projects/ops/sync", ""); res.StatusCode != 403 {
		t.Errorf("sync = %d", res.StatusCode)
	}
}

func TestNewRunbookInASyncedProject(t *testing.T) {
	h, gh := gitWorld(t)
	h.loginAs("bob", "bob-password")
	newFile := "apiVersion: taskfleets.com/v1alpha1\nkind: Runbook\nmetadata: {name: fresh}\nspec: {folder: db/backups, script: 'true'}\n"
	b, _ := json.Marshal(SaveRequest{YAML: newFile})
	res, body := h.do("POST", "/api/projects/ops/runbooks", string(b))
	if res.StatusCode != 201 {
		t.Fatalf("create = %d %s", res.StatusCode, body)
	}
	if len(gh.puts) != 1 || !strings.HasSuffix(gh.puts[0], " runbooks/db/backups/fresh.yaml ") {
		t.Errorf("puts = %v", gh.puts)
	}
	clash := strings.Replace(strings.Replace(newFile, "fresh", "existing", 1), "folder: db/backups, ", "", 1)
	b, _ = json.Marshal(SaveRequest{YAML: clash})
	if res, body := h.do("POST", "/api/projects/ops/runbooks", string(b)); res.StatusCode != 409 {
		t.Errorf("existing file = %d %s", res.StatusCode, body)
	}
}

func TestEditingARunbookWithoutGitChangesTheCluster(t *testing.T) {
	h, _ := gitWorld(t)
	h.loginAs("bob", "bob-password")
	_, body := h.do("GET", "/api/runbooks/lab/hello/source", "")
	var src SourceResponse
	_ = json.Unmarshal([]byte(body), &src)
	if src.Git != nil || !strings.Contains(src.YAML, "name: hello") || strings.Contains(src.YAML, "status") || strings.Contains(src.YAML, "namespace") {
		t.Fatalf("source = %+v", src)
	}
	edited := strings.Replace(src.YAML, "echo hi", "echo changed", 1)
	b, _ := json.Marshal(SaveRequest{YAML: edited})
	if res, body := h.do("PUT", "/api/runbooks/lab/hello/source", string(b)); res.StatusCode != 200 {
		t.Fatalf("save = %d %s", res.StatusCode, body)
	}
	var rb tfv1.Runbook
	_ = h.c.Get(context.Background(), client.ObjectKey{Namespace: "lab", Name: "hello"}, &rb)
	if *rb.Spec.Script != "echo changed" {
		t.Errorf("script = %q", *rb.Spec.Script)
	}
	renamed := strings.Replace(edited, "name: hello", "name: other", 1)
	b, _ = json.Marshal(SaveRequest{YAML: renamed})
	if res, _ := h.do("PUT", "/api/runbooks/lab/hello/source", string(b)); res.StatusCode != 422 {
		t.Errorf("rename = %d", res.StatusCode)
	}
	b, _ = json.Marshal(SaveRequest{YAML: renamed})
	if res, body := h.do("POST", "/api/projects/lab/runbooks", string(b)); res.StatusCode != 201 {
		t.Errorf("create = %d %s", res.StatusCode, body)
	}
}

func TestProjectsShowTheirGitState(t *testing.T) {
	h, _ := gitWorld(t)
	h.loginAs("bob", "bob-password")
	if res, _ := h.do("POST", "/api/projects/ops/sync", ""); res.StatusCode != 202 {
		t.Errorf("sync = %d", res.StatusCode)
	}
	if res, _ := h.do("POST", "/api/projects/lab/sync", ""); res.StatusCode != 404 {
		t.Errorf("sync without git = %d", res.StatusCode)
	}
	_, body := h.do("GET", "/api/projects", "")
	var ps []Project
	_ = json.Unmarshal([]byte(body), &ps)
	for _, p := range ps {
		switch p.Namespace {
		case "ops":
			if p.Git == nil || p.Git.Commit != "c1" || len(p.Git.PullRequests) != 1 || !p.CanSync || !p.CanCreate || !p.Git.Editable {
				t.Errorf("ops = %+v %+v", p, p.Git)
			}
		case "lab":
			if p.Git != nil || p.CanSync || !p.CanCreate {
				t.Errorf("lab = %+v", p)
			}
		}
	}
}

type readOnlyGitHub struct{ fakeGitHub }

func (*readOnlyGitHub) CreateBranch(context.Context, github.Repo, string, string) error {
	return &github.APIError{Status: 403, Message: "Resource not accessible by integration"}
}

func TestAReadOnlyAppSaysWhatItNeeds(t *testing.T) {
	h, gh := gitWorld(t)
	h.server.GitHub = &readOnlyGitHub{fakeGitHub: fakeGitHub{files: gh.files}}
	h.loginAs("bob", "bob-password")
	b, _ := json.Marshal(SaveRequest{YAML: strings.Replace(helloFile, "echo one", "echo two", 1)})
	res, body := h.do("PUT", "/api/runbooks/ops/synced/source", string(b))
	if res.StatusCode != 409 || !strings.Contains(body, "Pull requests (read and write)") {
		t.Errorf("save = %d %s", res.StatusCode, body)
	}
}
