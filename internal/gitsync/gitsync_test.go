package gitsync

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
)

var src = Source{Namespace: "ops", Name: "main", Dir: "runbooks", Commit: "abc"}

func TestParseAppliesOnlyRunbooksAndSchedules(t *testing.T) {
	files := []File{
		{Path: "runbooks/hello.yaml", Content: []byte(`
# a comment before the document
apiVersion: taskfleets.com/v1alpha1
kind: Runbook
metadata:
  name: hello
  labels: {team: sre}
spec:
  script: echo hi
---
apiVersion: taskfleets.com/v1alpha1
kind: Schedule
metadata: {name: hello-nightly}
spec: {runbookRef: hello, cron: "0 3 * * *"}
`)},
		{Path: "runbooks/database/backups/pg.yml", Content: []byte(`
apiVersion: taskfleets.com/v1alpha1
kind: Runbook
metadata: {name: pg}
spec: {script: "true"}
`)},
		{Path: "runbooks/kubernetes/pinned.yaml", Content: []byte(`
apiVersion: taskfleets.com/v1alpha1
kind: Runbook
metadata: {name: pinned}
spec: {folder: elsewhere, script: "true"}
`)},
		{Path: "runbooks/evil.yaml", Content: []byte(`
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata: {name: everyone-admin}
`)},
		{Path: "runbooks/other-ns.yaml", Content: []byte(`
apiVersion: taskfleets.com/v1alpha1
kind: Runbook
metadata: {name: sneaky, namespace: kube-system}
spec: {script: "true"}
`)},
		{Path: "runbooks/typo.yaml", Content: []byte(`
apiVersion: taskfleets.com/v1alpha1
kind: Runbook
metadata: {name: typo}
spec: {unknownField: "true"}
`)},
		{Path: "runbooks/dup.yaml", Content: []byte(`
apiVersion: taskfleets.com/v1alpha1
kind: Runbook
metadata: {name: hello}
spec: {script: "true"}
`)},
		{Path: "runbooks/broken.yaml", Content: []byte("kind: [unclosed")},
		{Path: "runbooks/huge.yaml", Content: nil},
	}
	p := Parse(src, files)

	got := map[string]string{}
	for _, o := range p.Objects {
		if o.GetNamespace() != "ops" || o.GetLabels()[tfv1.LabelGitSource] != "main" || o.GetAnnotations()[tfv1.AnnotationGitCommit] != "abc" {
			t.Errorf("%s: metadata %+v %+v", o.GetName(), o.GetLabels(), o.GetAnnotations())
		}
		folder := ""
		if rb, ok := o.(*tfv1.Runbook); ok {
			folder = rb.Spec.Folder
		}
		got[o.GetObjectKind().GroupVersionKind().Kind+"/"+o.GetName()] = folder
	}
	want := map[string]string{
		"Runbook/hello": "", "Schedule/hello-nightly": "",
		"Runbook/pg": "database/backups", "Runbook/pinned": "elsewhere",
	}
	if len(got) != len(want) {
		t.Errorf("objects = %v", got)
	}
	for k, v := range want {
		if f, ok := got[k]; !ok || f != v {
			t.Errorf("%s: folder %q, want %q (present %v)", k, f, v, ok)
		}
	}
	for _, o := range p.Objects {
		if o.GetName() == "hello" && o.GetLabels()["team"] != "sre" {
			t.Error("labels from the file must be kept")
		}
	}

	problems := map[string]string{}
	for _, pr := range p.Problems {
		problems[pr.Path] = pr.Message
	}
	for file, want := range map[string]string{
		"runbooks/evil.yaml":     "only taskfleets.com/v1alpha1 Runbook, Schedule and Webhook",
		"runbooks/other-ns.yaml": "not this project's",
		"runbooks/typo.yaml":     "unknownField",
		"runbooks/dup.yaml":      "also defined in runbooks/hello.yaml",
		"runbooks/broken.yaml":   "YAML",
		"runbooks/huge.yaml":     "larger than",
	} {
		if !strings.Contains(problems[file], want) {
			t.Errorf("%s: problem %q, want it to mention %q", file, problems[file], want)
		}
	}
	for _, f := range []string{"runbooks/evil.yaml", "runbooks/broken.yaml", "runbooks/huge.yaml"} {
		if !p.BrokenFiles[f] {
			t.Errorf("%s should be marked broken so its objects are not pruned", f)
		}
	}
}

func TestFolderOf(t *testing.T) {
	for _, tc := range []struct{ dir, file, want string }{
		{"", "hello.yaml", ""},
		{"", "a/b/hello.yaml", "a/b"},
		{"runbooks", "runbooks/hello.yaml", ""},
		{"runbooks", "runbooks/a/hello.yaml", "a"},
	} {
		if got := folderOf(tc.dir, tc.file); got != tc.want {
			t.Errorf("folderOf(%q, %q) = %q, want %q", tc.dir, tc.file, got, tc.want)
		}
	}
	if CleanDir("/runbooks/../x/") != "x" || CleanDir("") != "" {
		t.Error("CleanDir")
	}
}

func TestReadClonesTheBranch(t *testing.T) {
	dir := t.TempDir()
	repo, err := git.PlainInitWithOptions(dir, &git.PlainInitOptions{
		InitOptions: git.InitOptions{DefaultBranch: "refs/heads/main"},
	})
	if err != nil {
		t.Fatal(err)
	}
	write := func(p, s string) {
		full := filepath.Join(dir, p)
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("runbooks/a/hello.yaml", "kind: Runbook\n")
	write("runbooks/notes.md", "ignored")
	write("runbooks/.hidden/x.yaml", "ignored")
	write("other/x.yaml", "outside the dir")
	wt, _ := repo.Worktree()
	_, _ = wt.Add(".")
	hash, err := wt.Commit("init", &git.CommitOptions{Author: &object.Signature{Name: "t", Email: "t@t", When: time.Now()}})
	if err != nil {
		t.Fatal(err)
	}

	f := &Fetcher{}
	commit, files, err := f.Read(context.Background(), dir, "main", "runbooks")
	if err != nil {
		t.Fatal(err)
	}
	if commit != hash.String() {
		t.Errorf("commit = %s, want %s", commit, hash)
	}
	if len(files) != 1 || files[0].Path != "runbooks/a/hello.yaml" || string(files[0].Content) != "kind: Runbook\n" {
		t.Errorf("files = %+v", files)
	}
	if _, _, err := f.Read(context.Background(), dir, "nope", ""); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("missing branch: %v", err)
	}
	if _, _, err := f.Read(context.Background(), dir, "main", "missing"); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("missing path: %v", err)
	}
}

func TestParseAppliesWebhooks(t *testing.T) {
	files := []File{{Path: "runbooks/hooks/alerts.yaml", Content: []byte(`
apiVersion: taskfleets.com/v1alpha1
kind: Webhook
metadata: {name: restart-on-alert}
spec:
  runbookRef: restart-app
  forEach: "{.alerts[*]}"
  params:
  - {name: deployment, from: "{.labels.deployment}"}
  tokenHash: sha256:` + strings.Repeat("ab", 32) + `
`)}}
	got := Parse(src, files)
	if len(got.Problems) != 0 || len(got.Objects) != 1 {
		t.Fatalf("parsed %+v", got)
	}
	wh, ok := got.Objects[0].(*tfv1.Webhook)
	if !ok || wh.Namespace != "ops" || wh.Spec.RunbookRef != "restart-app" || wh.Labels[tfv1.LabelGitSource] != "main" {
		t.Fatalf("webhook = %+v", got.Objects[0])
	}
}
