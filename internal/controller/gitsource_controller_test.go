package controller

import (
	"context"
	"errors"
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
	"github.com/kevinfinalboss/taskfleets/internal/github"
	"github.com/kevinfinalboss/taskfleets/internal/gitsync"
)

type fakeRepo struct {
	commit string
	files  map[string]string
	err    error
}

func (f *fakeRepo) Read(_ context.Context, url, branch, dir string) (string, []gitsync.File, error) {
	if f.err != nil {
		return "", nil, f.err
	}
	var out []gitsync.File
	for p, c := range f.files {
		if strings.HasPrefix(p, dir+"/") {
			out = append(out, gitsync.File{Path: p, Content: []byte(c)})
		}
	}
	return f.commit, out, nil
}

type fakePRs struct{}

func (fakePRs) OpenPullRequests(context.Context, github.Repo, string) ([]github.PullRequest, error) {
	return []github.PullRequest{{Number: 3, Title: "Edit hello", URL: "https://github.com/acme/rb/pull/3", Body: "x " + github.AuthorMarker("ana")}}, nil
}

func runbookYAML(name string) string {
	return "apiVersion: taskfleets.com/v1alpha1\nkind: Runbook\nmetadata: {name: " + name + "}\nspec: {script: 'true'}\n"
}

type gitEnv struct {
	t    *testing.T
	ctx  context.Context
	c    client.Client
	repo *fakeRepo
	r    *GitSourceReconciler
}

func newGitEnv(t *testing.T, objs ...client.Object) *gitEnv {
	s := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(s)
	_ = tfv1.AddToScheme(s)
	gs := &tfv1.GitSource{
		ObjectMeta: metav1.ObjectMeta{Name: "main", Namespace: "ops", UID: "gs-uid"},
		Spec:       tfv1.GitSourceSpec{URL: "https://github.com/acme/rb", Branch: "main", Path: "runbooks", IntervalSeconds: 60},
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(append(objs, gs)...).
		WithStatusSubresource(&tfv1.GitSource{}).Build()
	repo := &fakeRepo{commit: "c1", files: map[string]string{
		"runbooks/hello.yaml":         runbookYAML("hello"),
		"runbooks/db/backups/pg.yaml": runbookYAML("pg"),
		"runbooks/manual.yaml":        runbookYAML("manual"),
		"runbooks/nightly.yaml":       "apiVersion: taskfleets.com/v1alpha1\nkind: Schedule\nmetadata: {name: nightly}\nspec: {runbookRef: pg, cron: '0 3 * * *'}\n",
		"elsewhere/ignored.yaml":      runbookYAML("ignored"),
	}}
	return &gitEnv{t: t, ctx: context.Background(), c: c, repo: repo, r: &GitSourceReconciler{
		Client: c, Scheme: s, Reader: repo, PullRequests: fakePRs{},
		Now: func() time.Time { return time.Unix(1_700_000_000, 0) },
	}}
}

func (e *gitEnv) sync() *tfv1.GitSource {
	e.t.Helper()
	res, err := e.r.Reconcile(e.ctx, ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "ops", Name: "main"}})
	if err != nil {
		e.t.Fatal(err)
	}
	if res.RequeueAfter != time.Minute {
		e.t.Errorf("requeue after %v, want the interval", res.RequeueAfter)
	}
	var gs tfv1.GitSource
	if err := e.c.Get(e.ctx, types.NamespacedName{Namespace: "ops", Name: "main"}, &gs); err != nil {
		e.t.Fatal(err)
	}
	return &gs
}

func (e *gitEnv) runbook(name string) (*tfv1.Runbook, bool) {
	var rb tfv1.Runbook
	err := e.c.Get(e.ctx, types.NamespacedName{Namespace: "ops", Name: name}, &rb)
	return &rb, err == nil
}

func TestGitSourceAppliesAndPrunes(t *testing.T) {
	manual := &tfv1.Runbook{
		ObjectMeta: metav1.ObjectMeta{Name: "manual", Namespace: "ops"},
		Spec:       tfv1.RunbookSpec{Script: new("echo by hand")},
	}
	e := newGitEnv(t, manual)
	gs := e.sync()

	if gs.Status.Commit != "c1" || gs.Status.Runbooks != 2 || gs.Status.Schedules != 1 || gs.Status.Message != "" {
		t.Fatalf("status = %+v", gs.Status)
	}
	pg, ok := e.runbook("pg")
	if !ok || pg.Spec.Folder != "db/backups" || pg.Labels[tfv1.LabelGitSource] != "main" ||
		pg.Annotations[tfv1.AnnotationGitPath] != "runbooks/db/backups/pg.yaml" {
		t.Fatalf("pg = %+v", pg.ObjectMeta)
	}
	if len(pg.OwnerReferences) != 1 || pg.OwnerReferences[0].Name != "main" {
		t.Errorf("owner = %+v", pg.OwnerReferences)
	}
	if _, ok := e.runbook("ignored"); ok {
		t.Error("files outside the path must not be applied")
	}
	// the hand-made runbook is left alone and reported
	if m, _ := e.runbook("manual"); *m.Spec.Script != "echo by hand" {
		t.Error("an object the source does not manage must not be overwritten")
	}
	if len(gs.Status.Problems) != 1 || !strings.Contains(gs.Status.Problems[0].Message, "not managed by this GitSource") {
		t.Errorf("problems = %+v", gs.Status.Problems)
	}
	if len(gs.Status.PullRequests) != 1 || gs.Status.PullRequests[0].Author != "ana" {
		t.Errorf("pull requests = %+v", gs.Status.PullRequests)
	}

	// a broken file keeps what it had; a removed file is pruned
	e.repo.commit = "c2"
	e.repo.files["runbooks/hello.yaml"] = "kind: [broken"
	delete(e.repo.files, "runbooks/db/backups/pg.yaml")
	gs = e.sync()
	if _, ok := e.runbook("hello"); !ok {
		t.Error("a runbook whose file is broken must not be deleted")
	}
	if _, ok := e.runbook("pg"); ok {
		t.Error("a runbook removed from the repository must be deleted")
	}
	if _, ok := e.runbook("manual"); !ok {
		t.Error("unmanaged objects are never pruned")
	}
	if gs.Status.Commit != "c2" {
		t.Errorf("commit = %s", gs.Status.Commit)
	}

	// an unreadable repository changes nothing but the message
	e.repo.err = errors.New("cannot read the repository")
	gs = e.sync()
	if gs.Status.Message != "cannot read the repository" || gs.Status.Commit != "c2" {
		t.Errorf("status = %+v", gs.Status)
	}
	if _, ok := e.runbook("hello"); !ok {
		t.Error("a failed read must not delete anything")
	}
}

func TestSuspendedGitSourceDoesNothing(t *testing.T) {
	e := newGitEnv(t)
	var gs tfv1.GitSource
	_ = e.c.Get(e.ctx, types.NamespacedName{Namespace: "ops", Name: "main"}, &gs)
	gs.Spec.Suspend = true
	_ = e.c.Update(e.ctx, &gs)
	if _, err := e.r.Reconcile(e.ctx, ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "ops", Name: "main"}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.runbook("hello"); ok {
		t.Error("a suspended source must not apply")
	}
}
