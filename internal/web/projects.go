package web

import (
	"net/http"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/config"
)

// Annotations on a namespace that name and describe it as a project.
const (
	AnnotationProjectName        = "taskfleets.com/project-name"
	AnnotationProjectDescription = "taskfleets.com/project-description"
)

// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch

// Project is a namespace with runbooks in it.
type Project struct {
	Namespace   string `json:"namespace"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Runbooks    int    `json:"runbooks"`
	// Git is set when the project is synced from a repository.
	Git *ProjectGit `json:"git,omitempty"`
	// CanSync and CanCreate are for admins of the project.
	CanSync   bool `json:"canSync"`
	CanCreate bool `json:"canCreate"`
}

// ProjectGit is how a project's sync is going.
type ProjectGit struct {
	Source       string             `json:"source"`
	URL          string             `json:"url"`
	Branch       string             `json:"branch"`
	Path         string             `json:"path,omitempty"`
	Commit       string             `json:"commit,omitempty"`
	LastSyncTime *time.Time         `json:"lastSyncTime,omitempty"`
	Suspended    bool               `json:"suspended"`
	Message      string             `json:"message,omitempty"`
	Problems     []tfv1.SyncProblem `json:"problems"`
	PullRequests []tfv1.PullRequest `json:"pullRequests"`
	// Editable is whether edits can become pull requests: the GitHub App
	// is configured.
	Editable bool `json:"editable"`
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	var list tfv1.RunbookList
	if err := s.Client.List(r.Context(), &list); err != nil {
		writeInternal(w, r, err)
		return
	}
	counts := map[string]int{}
	for i := range list.Items {
		if s.roleFor(r, &list.Items[i]).CanSee() {
			counts[list.Items[i].Namespace]++
		}
	}
	// a synced project with no runbooks yet is still a project
	var sources tfv1.GitSourceList
	if err := s.Client.List(r.Context(), &sources); err != nil {
		writeInternal(w, r, err)
		return
	}
	git := map[string]*tfv1.GitSource{}
	for i := range sources.Items {
		gs := &sources.Items[i]
		if prev, ok := git[gs.Namespace]; ok && prev.Name < gs.Name {
			continue
		}
		git[gs.Namespace] = gs
		if _, ok := counts[gs.Namespace]; !ok && s.Access.SeesAnything(userOf(r), gs.Namespace) {
			counts[gs.Namespace] = 0
		}
	}
	out := make([]Project, 0, len(counts))
	for ns, n := range counts {
		admin := s.roleIn(r, ns, "") == config.RoleAdmin
		p := Project{Namespace: ns, Name: ns, Runbooks: n, CanCreate: admin}
		if gs := git[ns]; gs != nil {
			p.Git = projectGit(gs, s.GitHub != nil)
			p.CanSync = admin
			p.CanCreate = admin && s.GitHub != nil
		}
		var obj corev1.Namespace
		err := s.Client.Get(r.Context(), client.ObjectKey{Name: ns}, &obj)
		switch {
		case err == nil:
			if name := strings.TrimSpace(obj.Annotations[AnnotationProjectName]); name != "" {
				p.Name = name
			}
			p.Description = strings.TrimSpace(obj.Annotations[AnnotationProjectDescription])
		case !apierrors.IsNotFound(err):
			writeInternal(w, r, err)
			return
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Project) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.Namespace, b.Namespace)
	})
	writeJSON(w, http.StatusOK, out)
}

func projectGit(gs *tfv1.GitSource, editable bool) *ProjectGit {
	g := &ProjectGit{
		Source: gs.Name, URL: gs.Spec.URL, Branch: branchOf(gs), Path: gs.Spec.Path,
		Commit: gs.Status.Commit, LastSyncTime: timePtr(gs.Status.LastSyncTime), Suspended: gs.Spec.Suspend,
		Message: gs.Status.Message, Problems: gs.Status.Problems, PullRequests: gs.Status.PullRequests,
		Editable: editable,
	}
	if g.Problems == nil {
		g.Problems = []tfv1.SyncProblem{}
	}
	if g.PullRequests == nil {
		g.PullRequests = []tfv1.PullRequest{}
	}
	return g
}
