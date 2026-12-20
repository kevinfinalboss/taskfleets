package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/config"
	"github.com/kevinfinalboss/taskfleets/internal/controller"
	"github.com/kevinfinalboss/taskfleets/internal/github"
	"github.com/kevinfinalboss/taskfleets/internal/gitsync"
)

// GitHub is what the UI needs from GitHub to turn edits into pull requests.
type GitHub interface {
	BranchSHA(ctx context.Context, repo github.Repo, branch string) (string, error)
	CreateBranch(ctx context.Context, repo github.Repo, branch, sha string) error
	GetFile(ctx context.Context, repo github.Repo, file, branch string) (github.File, error)
	PutFile(ctx context.Context, repo github.Repo, file, branch, message string, content []byte, sha string) error
	OpenPullRequest(ctx context.Context, repo github.Repo, head, base, title, body string) (github.PullRequest, error)
}

// kindRunbook is the kind the editor works on.
const kindRunbook = "Runbook"

// errFileProblems answers a file that does not pass the checks.
const errFileProblems = "the file has problems"

// maxSource caps an edited file.
const maxSource = 256 << 10

// gitSourceOf is the GitSource of a project, if it has one.
func (s *Server) gitSourceOf(ctx context.Context, namespace string) (*tfv1.GitSource, error) {
	var list tfv1.GitSourceList
	if err := s.Client.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	if len(list.Items) == 0 {
		return nil, nil
	}
	slices.SortFunc(list.Items, func(a, b tfv1.GitSource) int { return strings.Compare(a.Name, b.Name) })
	return &list.Items[0], nil
}

func branchOf(gs *tfv1.GitSource) string {
	if gs.Spec.Branch == "" {
		return "main"
	}
	return gs.Spec.Branch
}

// fileURL links to a file on GitHub.
func fileURL(gs *tfv1.GitSource, file string) string {
	return strings.TrimSuffix(strings.TrimSuffix(gs.Spec.URL, "/"), ".git") + "/blob/" + branchOf(gs) + "/" + file
}

// SourceResponse is what the editor opens.
type SourceResponse struct {
	YAML string `json:"yaml"`
	// Git is set when saving opens a pull request instead of changing the
	// cluster.
	Git *SourceGit `json:"git,omitempty"`
}

// SourceGit says where in Git a runbook lives.
type SourceGit struct {
	Repository string `json:"repository"`
	Branch     string `json:"branch"`
	Path       string `json:"path"`
	// SHA of the file when it was read; saving refuses if it changed since.
	SHA string `json:"sha,omitempty"`
	URL string `json:"url"`
}

// SaveRequest is an edited or new runbook file.
type SaveRequest struct {
	YAML string `json:"yaml"`
	// Message describes the change, for the commit and the pull request.
	Message string `json:"message"`
	// SHA is the file's SHA the editor opened, for edits of synced files.
	SHA string `json:"sha,omitempty"`
}

// SaveResponse says what saving did.
type SaveResponse struct {
	// PullRequest is set when the change went to Git.
	PullRequest *tfv1.PullRequest `json:"pullRequest,omitempty"`
	// Runbook is set when the change went straight to the cluster.
	Runbook *startResponse `json:"runbook,omitempty"`
	// Webhook is set when a webhook went straight to the cluster.
	Webhook *startResponse `json:"webhook,omitempty"`
}

func (s *Server) canEdit(r *http.Request, namespace, folder string) bool {
	return s.roleIn(r, namespace, folder) == config.RoleAdmin
}

func (s *Server) getSource(w http.ResponseWriter, r *http.Request) {
	rb, ok := s.runbook(w, r)
	if !ok {
		return
	}
	if !s.canEdit(r, rb.Namespace, rb.Spec.Folder) {
		writeError(w, http.StatusForbidden, "only admins of this folder can edit its runbooks")
		return
	}
	if src := rb.Labels[tfv1.LabelGitSource]; src != "" {
		gs, repo, ok := s.gitFor(w, r, rb.Namespace, src)
		if !ok {
			return
		}
		file := rb.Annotations[tfv1.AnnotationGitPath]
		f, err := s.GitHub.GetFile(r.Context(), repo, file, branchOf(gs))
		if err != nil {
			writeGitError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, SourceResponse{YAML: string(f.Content), Git: &SourceGit{
			Repository: repo.String(), Branch: branchOf(gs), Path: file, SHA: f.SHA, URL: fileURL(gs, file),
		}})
		return
	}
	b, err := runbookYAML(rb)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, SourceResponse{YAML: string(b)})
}

// gitFor finds the GitSource that manages a project's runbooks, and checks
// that taskfleets can open pull requests on its repository.
func (s *Server) gitFor(w http.ResponseWriter, r *http.Request, namespace, name string) (*tfv1.GitSource, github.Repo, bool) {
	var gs tfv1.GitSource
	if err := s.Client.Get(r.Context(), client.ObjectKey{Namespace: namespace, Name: name}, &gs); err != nil {
		if apierrors.IsNotFound(err) {
			writeError(w, http.StatusConflict, "this runbook came from GitSource "+name+", which no longer exists")
		} else {
			writeInternal(w, r, err)
		}
		return nil, github.Repo{}, false
	}
	if s.GitHub == nil {
		writeError(w, http.StatusConflict, "this runbook lives in Git, and editing it needs the taskfleets GitHub App; set github in the config")
		return nil, github.Repo{}, false
	}
	repo, err := github.ParseURL(gs.Spec.URL)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return nil, github.Repo{}, false
	}
	return &gs, repo, true
}

func writeGitError(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *github.APIError
	switch {
	case errors.Is(err, github.ErrNotFound):
		writeError(w, http.StatusConflict, "the file is not in the repository any more; sync the project and try again")
	case errors.As(err, &apiErr) && apiErr.Status == http.StatusForbidden:
		writeError(w, http.StatusConflict, "the taskfleets GitHub App cannot write to this repository: "+
			"give it Contents and Pull requests (read and write) and install it there")
	case errors.As(err, &apiErr):
		writeError(w, http.StatusBadGateway, apiErr.Error())
	case strings.Contains(err.Error(), "not installed"):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeInternal(w, r, err)
	}
}

// runbookYAML is a runbook as someone would write it: no status and none of
// the fields the cluster fills in.
func runbookYAML(rb *tfv1.Runbook) ([]byte, error) {
	clean := &tfv1.Runbook{
		TypeMeta: metav1.TypeMeta{APIVersion: tfv1.GroupVersion.String(), Kind: "Runbook"},
		ObjectMeta: metav1.ObjectMeta{
			Name:        rb.Name,
			Labels:      rb.Labels,
			Annotations: without(rb.Annotations, "kubectl.kubernetes.io/last-applied-configuration"),
		},
		Spec: rb.Spec,
	}
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(clean)
	if err != nil {
		return nil, err
	}
	delete(m, "status")
	if meta, ok := m["metadata"].(map[string]any); ok {
		delete(meta, "creationTimestamp")
	}
	return yaml.Marshal(m)
}

func without(m map[string]string, drop ...string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := map[string]string{}
	for k, v := range m {
		if !slices.Contains(drop, k) {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func readSave(w http.ResponseWriter, r *http.Request) (SaveRequest, bool) {
	var req SaveRequest
	if !readJSON(w, r, &req) {
		return req, false
	}
	req.Message = strings.TrimSpace(req.Message)
	switch {
	case len(req.YAML) > maxSource:
		writeError(w, http.StatusBadRequest, "the file is too large")
		return req, false
	case strings.TrimSpace(req.YAML) == "":
		writeError(w, http.StatusBadRequest, "the file is empty")
		return req, false
	case len(req.Message) > 200:
		writeError(w, http.StatusBadRequest, "keep the message under 200 characters")
		return req, false
	}
	return req, true
}

// SaveProblems is a 422 answer listing what is wrong with the file.
type SaveProblems struct {
	Error    string             `json:"error"`
	Problems []tfv1.SyncProblem `json:"problems"`
}

func (s *Server) saveSource(w http.ResponseWriter, r *http.Request) {
	rb, ok := s.runbook(w, r)
	if !ok {
		return
	}
	if !s.canEdit(r, rb.Namespace, rb.Spec.Folder) {
		audit(r, "edit", rb.Namespace+"/"+rb.Name, "denied")
		writeError(w, http.StatusForbidden, "only admins of this folder can edit its runbooks")
		return
	}
	req, ok := readSave(w, r)
	if !ok {
		return
	}
	if src := rb.Labels[tfv1.LabelGitSource]; src != "" {
		s.proposeEdit(w, r, rb, src, req)
		return
	}
	s.saveDirect(w, r, rb.Namespace, rb, req)
}

func (s *Server) createRunbook(w http.ResponseWriter, r *http.Request) {
	ns := r.PathValue("ns")
	req, ok := readSave(w, r)
	if !ok {
		return
	}
	gs, err := s.gitSourceOf(r.Context(), ns)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	if gs == nil {
		s.saveDirect(w, r, ns, nil, req)
		return
	}
	s.proposeNew(w, r, gs, req)
}

// saveDirect creates or updates a runbook of a project without Git.
func (s *Server) saveDirect(w http.ResponseWriter, r *http.Request, ns string, existing *tfv1.Runbook, req SaveRequest) {
	parsed := gitsync.Parse(gitsync.Source{Namespace: ns}, []gitsync.File{{Path: "runbook.yaml", Content: []byte(req.YAML)}})
	if len(parsed.Problems) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, SaveProblems{Error: errFileProblems, Problems: parsed.Problems})
		return
	}
	if len(parsed.Objects) != 1 || kindName(parsed.Objects[0])[0] != kindRunbook {
		writeError(w, http.StatusUnprocessableEntity, "the file must hold exactly one Runbook")
		return
	}
	next := parsed.Objects[0].(*tfv1.Runbook)
	delete(next.Labels, tfv1.LabelGitSource)
	delete(next.Annotations, tfv1.AnnotationGitPath)
	delete(next.Annotations, tfv1.AnnotationGitCommit)
	if len(next.Labels) == 0 {
		next.Labels = nil
	}
	if len(next.Annotations) == 0 {
		next.Annotations = nil
	}
	target := ns + "/" + next.Name
	if !s.canEdit(r, ns, next.Spec.Folder) {
		audit(r, "edit", target, "denied", "folder", next.Spec.Folder)
		writeError(w, http.StatusForbidden, "you are not an admin of folder "+quoteFolder(next.Spec.Folder))
		return
	}
	if existing == nil {
		if err := s.Client.Create(r.Context(), next); err != nil {
			writeKubeError(w, r, err)
			return
		}
		audit(r, "create-runbook", target, "ok")
		writeJSON(w, http.StatusCreated, SaveResponse{Runbook: &startResponse{Namespace: ns, Name: next.Name}})
		return
	}
	if next.Name != existing.Name {
		writeError(w, http.StatusUnprocessableEntity, "renaming is not supported; create a new runbook instead")
		return
	}
	existing.Labels, existing.Annotations, existing.Spec = next.Labels, next.Annotations, next.Spec
	if err := s.Client.Update(r.Context(), existing); err != nil {
		writeKubeError(w, r, err)
		return
	}
	audit(r, "edit", target, "ok")
	writeJSON(w, http.StatusOK, SaveResponse{Runbook: &startResponse{Namespace: ns, Name: next.Name}})
}

func quoteFolder(f string) string {
	if f == "" {
		return "the project root"
	}
	return strconv.Quote(f)
}

func writeKubeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case apierrors.IsAlreadyExists(err):
		writeError(w, http.StatusConflict, "a runbook with this name already exists")
	case apierrors.IsConflict(err):
		writeError(w, http.StatusConflict, "the runbook changed meanwhile; reload and try again")
	case apierrors.IsInvalid(err) || apierrors.IsBadRequest(err):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	default:
		writeInternal(w, r, err)
	}
}

func objKey(obj client.Object) string {
	return obj.GetObjectKind().GroupVersionKind().Kind + "/" + obj.GetName()
}

func kindName(obj client.Object) [2]string {
	return [2]string{obj.GetObjectKind().GroupVersionKind().Kind, obj.GetName()}
}

// checkFile parses a file of a synced project as the sync would, checks the
// user may edit every folder it touches, and asks the API server to validate
// each object without saving it.
func (s *Server) checkFile(w http.ResponseWriter, r *http.Request, gs *tfv1.GitSource, file string, content []byte) bool {
	parsed := gitsync.Parse(gitsync.Source{Namespace: gs.Namespace, Name: gs.Name, Dir: gs.Spec.Path},
		[]gitsync.File{{Path: file, Content: content}})
	problems := parsed.Problems
	for _, obj := range parsed.Objects {
		folder := ""
		switch o := obj.(type) {
		case *tfv1.Runbook:
			folder = o.Spec.Folder
		case *tfv1.Webhook:
			var rb tfv1.Runbook
			if err := s.Client.Get(r.Context(), client.ObjectKey{Namespace: gs.Namespace, Name: o.Spec.RunbookRef}, &rb); err == nil {
				folder = rb.Spec.Folder
			}
		}
		if !s.canEdit(r, gs.Namespace, folder) {
			problems = append(problems, tfv1.SyncProblem{Path: file, Object: objKey(obj),
				Message: "you are not an admin of folder " + quoteFolder(folder)})
			continue
		}
		if msg := s.dryRun(r.Context(), gs, obj); msg != "" {
			problems = append(problems, tfv1.SyncProblem{Path: file, Object: objKey(obj), Message: msg})
		}
	}
	if len(problems) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, SaveProblems{Error: errFileProblems, Problems: problems})
		return false
	}
	return true
}

func (s *Server) dryRun(ctx context.Context, gs *tfv1.GitSource, obj client.Object) string {
	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(obj.GetObjectKind().GroupVersionKind())
	err := s.Client.Get(ctx, client.ObjectKeyFromObject(obj), existing)
	if err == nil && existing.GetLabels()[tfv1.LabelGitSource] != gs.Name {
		return "already exists and is not managed by this project's GitSource"
	}
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		return err.Error()
	}
	delete(m, "status")
	if meta, ok := m["metadata"].(map[string]any); ok {
		delete(meta, "creationTimestamp")
	}
	err = s.Client.Apply(ctx, client.ApplyConfigurationFromUnstructured(&unstructured.Unstructured{Object: m}),
		client.FieldOwner(controller.FieldOwner), client.ForceOwnership, client.DryRunAll)
	if err != nil {
		return err.Error()
	}
	return ""
}

func (s *Server) proposeEdit(w http.ResponseWriter, r *http.Request, rb *tfv1.Runbook, source string, req SaveRequest) {
	gs, repo, ok := s.gitFor(w, r, rb.Namespace, source)
	if !ok {
		return
	}
	file := rb.Annotations[tfv1.AnnotationGitPath]
	current, err := s.GitHub.GetFile(r.Context(), repo, file, branchOf(gs))
	if err != nil {
		writeGitError(w, r, err)
		return
	}
	if req.SHA != "" && req.SHA != current.SHA {
		writeError(w, http.StatusConflict, "the file changed in Git since you opened it; reload to see the new version")
		return
	}
	if string(current.Content) == req.YAML {
		writeError(w, http.StatusBadRequest, "nothing changed")
		return
	}
	if !s.checkFile(w, r, gs, file, []byte(req.YAML)) {
		return
	}
	title := req.Message
	if title == "" {
		title = "Edit runbook " + rb.Name
	}
	s.openPullRequest(w, r, gs, repo, file, current.SHA, req.YAML, title, rb.Name)
}

func (s *Server) proposeNew(w http.ResponseWriter, r *http.Request, gs *tfv1.GitSource, req SaveRequest) {
	parsed := gitsync.Parse(gitsync.Source{Namespace: gs.Namespace, Name: gs.Name, Dir: gs.Spec.Path},
		[]gitsync.File{{Path: "new.yaml", Content: []byte(req.YAML)}})
	if len(parsed.Objects) != 1 || len(parsed.Problems) > 0 || kindName(parsed.Objects[0])[0] != kindRunbook {
		if len(parsed.Problems) > 0 {
			writeJSON(w, http.StatusUnprocessableEntity, SaveProblems{Error: errFileProblems, Problems: parsed.Problems})
		} else {
			writeError(w, http.StatusUnprocessableEntity, "the file must hold exactly one Runbook")
		}
		return
	}
	rb := parsed.Objects[0].(*tfv1.Runbook)
	file := path.Join(gitsync.CleanDir(gs.Spec.Path), config.CleanFolder(rb.Spec.Folder), rb.Name+".yaml")
	// the folder comes from where the file goes, so the file need not say it
	content := []byte(req.YAML)
	if !s.checkFile(w, r, gs, file, content) {
		return
	}
	repo, err := github.ParseURL(gs.Spec.URL)
	if err != nil || s.GitHub == nil {
		writeError(w, http.StatusConflict, "this project lives in Git, and adding runbooks needs the taskfleets GitHub App; set github in the config")
		return
	}
	if _, err := s.GitHub.GetFile(r.Context(), repo, file, branchOf(gs)); err == nil {
		writeError(w, http.StatusConflict, file+" already exists in the repository")
		return
	} else if !errors.Is(err, github.ErrNotFound) {
		writeGitError(w, r, err)
		return
	}
	title := req.Message
	if title == "" {
		title = "Add runbook " + rb.Name
	}
	s.openPullRequest(w, r, gs, repo, file, "", req.YAML, title, rb.Name)
}

func (s *Server) openPullRequest(w http.ResponseWriter, r *http.Request, gs *tfv1.GitSource, repo github.Repo,
	file, sha, content, title, runbook string) {
	user := userOf(r)
	base := branchOf(gs)
	ctx := r.Context()
	baseSHA, err := s.GitHub.BranchSHA(ctx, repo, base)
	if err != nil {
		writeGitError(w, r, err)
		return
	}
	branch := fmt.Sprintf("%s%s/%s-%d", github.BranchPrefix, safeRef(user.Name), safeRef(runbook), time.Now().Unix())
	if err := s.GitHub.CreateBranch(ctx, repo, branch, baseSHA); err != nil {
		writeGitError(w, r, err)
		return
	}
	msg := title + "\n\nRequested by " + user.Name + " in taskfleets."
	if err := s.GitHub.PutFile(ctx, repo, file, branch, msg, []byte(content), sha); err != nil {
		writeGitError(w, r, err)
		return
	}
	body := fmt.Sprintf("Requested by **%s** in taskfleets.\n\nChanges `%s` in project `%s`. "+
		"Once merged, taskfleets applies it at the next sync.\n\n%s", user.Name, file, gs.Namespace, github.AuthorMarker(user.Name))
	pr, err := s.GitHub.OpenPullRequest(ctx, repo, branch, base, title, body)
	if err != nil {
		writeGitError(w, r, err)
		return
	}
	audit(r, "propose", gs.Namespace+"/"+runbook, "ok", "pullRequest", pr.URL)
	s.requestSync(ctx, gs)
	writeJSON(w, http.StatusCreated, SaveResponse{PullRequest: &tfv1.PullRequest{
		Number: pr.Number, Title: pr.Title, URL: pr.URL, Author: user.Name,
	}})
}

func safeRef(s string) string {
	out := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, s)
	return strings.Trim(out, "-")
}

// requestSync asks the controller to sync now, which also refreshes the list
// of open pull requests.
func (s *Server) requestSync(ctx context.Context, gs *tfv1.GitSource) {
	patch := client.MergeFrom(gs.DeepCopy())
	if gs.Annotations == nil {
		gs.Annotations = map[string]string{}
	}
	gs.Annotations[tfv1.AnnotationSyncRequested] = time.Now().UTC().Format(time.RFC3339Nano)
	_ = s.Client.Patch(ctx, gs, patch)
}

func (s *Server) syncProject(w http.ResponseWriter, r *http.Request) {
	ns := r.PathValue("ns")
	if !s.Access.SeesAnything(userOf(r), ns) {
		writeError(w, http.StatusNotFound, "project "+ns+" does not exist")
		return
	}
	if s.roleIn(r, ns, "") != config.RoleAdmin {
		audit(r, "sync", ns, "denied")
		writeError(w, http.StatusForbidden, "only admins of this project can sync it")
		return
	}
	gs, err := s.gitSourceOf(r.Context(), ns)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	if gs == nil {
		writeError(w, http.StatusNotFound, "project "+ns+" is not synced from Git")
		return
	}
	s.requestSync(r.Context(), gs)
	audit(r, "sync", ns, "ok")
	w.WriteHeader(http.StatusAccepted)
}
