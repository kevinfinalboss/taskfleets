package web

import (
	"errors"
	"fmt"
	"net/http"
	"path"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/config"
	"github.com/kevinfinalboss/taskfleets/internal/github"
	"github.com/kevinfinalboss/taskfleets/internal/gitsync"
)

// +kubebuilder:rbac:groups=taskfleets.com,resources=webhooks,verbs=create;update;delete

const kindWebhook = "Webhook"

// webhook finds the webhook of the request and the user's role on its
// runbook. Users who cannot see the runbook get a 404, as if the webhook
// did not exist.
func (s *Server) webhook(w http.ResponseWriter, r *http.Request) (*tfv1.Webhook, config.Role, bool) {
	var wh tfv1.Webhook
	key := client.ObjectKey{Namespace: r.PathValue("ns"), Name: r.PathValue("name")}
	notFound := fmt.Sprintf("webhook %s/%s does not exist", key.Namespace, key.Name)
	if err := s.Client.Get(r.Context(), key, &wh); err != nil {
		if apierrors.IsNotFound(err) {
			writeError(w, http.StatusNotFound, notFound)
		} else {
			writeInternal(w, r, err)
		}
		return nil, "", false
	}
	role := s.roleOfWebhook(r, &wh)
	if !role.CanSee() {
		writeError(w, http.StatusNotFound, notFound)
		return nil, "", false
	}
	return &wh, role, true
}

// roleOfWebhook is the user's role on the runbook a webhook starts: who
// administers the runbook administers its webhooks.
func (s *Server) roleOfWebhook(r *http.Request, wh *tfv1.Webhook) config.Role {
	var rb tfv1.Runbook
	folder := ""
	if err := s.Client.Get(r.Context(), client.ObjectKey{Namespace: wh.Namespace, Name: wh.Spec.RunbookRef}, &rb); err == nil {
		folder = rb.Spec.Folder
	}
	return s.roleIn(r, wh.Namespace, folder)
}

// webhookYAML is a webhook as someone would write it.
func webhookYAML(wh *tfv1.Webhook) ([]byte, error) {
	clean := &tfv1.Webhook{
		TypeMeta: metav1.TypeMeta{APIVersion: tfv1.GroupVersion.String(), Kind: kindWebhook},
		ObjectMeta: metav1.ObjectMeta{
			Name:        wh.Name,
			Labels:      wh.Labels,
			Annotations: without(wh.Annotations, "kubectl.kubernetes.io/last-applied-configuration"),
		},
		Spec: wh.Spec,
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

func (s *Server) getWebhookSource(w http.ResponseWriter, r *http.Request) {
	wh, role, ok := s.webhook(w, r)
	if !ok {
		return
	}
	if role != config.RoleAdmin {
		writeError(w, http.StatusForbidden, "only admins of the runbook can edit its webhooks")
		return
	}
	if src := wh.Labels[tfv1.LabelGitSource]; src != "" {
		gs, repo, ok := s.gitFor(w, r, wh.Namespace, src)
		if !ok {
			return
		}
		file := wh.Annotations[tfv1.AnnotationGitPath]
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
	b, err := webhookYAML(wh)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, SourceResponse{YAML: string(b)})
}

func (s *Server) saveWebhookSource(w http.ResponseWriter, r *http.Request) {
	wh, role, ok := s.webhook(w, r)
	if !ok {
		return
	}
	target := wh.Namespace + "/" + wh.Name
	if role != config.RoleAdmin {
		audit(r, "edit-webhook", target, "denied")
		writeError(w, http.StatusForbidden, "only admins of the runbook can edit its webhooks")
		return
	}
	req, ok := readSave(w, r)
	if !ok {
		return
	}
	if src := wh.Labels[tfv1.LabelGitSource]; src != "" {
		gs, repo, ok := s.gitFor(w, r, wh.Namespace, src)
		if !ok {
			return
		}
		file := wh.Annotations[tfv1.AnnotationGitPath]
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
			title = "Edit webhook " + wh.Name
		}
		s.openPullRequest(w, r, gs, repo, file, current.SHA, req.YAML, title, wh.Name)
		return
	}
	s.saveWebhookDirect(w, r, wh.Namespace, wh, req)
}

func (s *Server) createWebhook(w http.ResponseWriter, r *http.Request) {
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
		s.saveWebhookDirect(w, r, ns, nil, req)
		return
	}
	wh, ok := s.oneWebhook(w, gitsync.Source{Namespace: gs.Namespace, Name: gs.Name, Dir: gs.Spec.Path}, req.YAML)
	if !ok {
		return
	}
	// next to the runbook it starts, or at the top
	dir := gitsync.CleanDir(gs.Spec.Path)
	var rb tfv1.Runbook
	if err := s.Client.Get(r.Context(), client.ObjectKey{Namespace: ns, Name: wh.Spec.RunbookRef}, &rb); err == nil {
		if p := rb.Annotations[tfv1.AnnotationGitPath]; p != "" {
			dir = path.Dir(p)
		}
	}
	file := path.Join(dir, wh.Name+".webhook.yaml")
	if !s.checkFile(w, r, gs, file, []byte(req.YAML)) {
		return
	}
	repo, err := github.ParseURL(gs.Spec.URL)
	if err != nil || s.GitHub == nil {
		writeError(w, http.StatusConflict, "this project lives in Git, and adding webhooks needs the taskfleets GitHub App; set github in the config")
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
		title = "Add webhook " + wh.Name
	}
	s.openPullRequest(w, r, gs, repo, file, "", req.YAML, title, wh.Name)
}

// oneWebhook parses a file that must hold one webhook.
func (s *Server) oneWebhook(w http.ResponseWriter, src gitsync.Source, content string) (*tfv1.Webhook, bool) {
	parsed := gitsync.Parse(src, []gitsync.File{{Path: "webhook.yaml", Content: []byte(content)}})
	if len(parsed.Problems) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, SaveProblems{Error: errFileProblems, Problems: parsed.Problems})
		return nil, false
	}
	if len(parsed.Objects) != 1 || kindName(parsed.Objects[0])[0] != kindWebhook {
		writeError(w, http.StatusUnprocessableEntity, "the file must hold exactly one Webhook")
		return nil, false
	}
	return parsed.Objects[0].(*tfv1.Webhook), true
}

// saveWebhookDirect creates or updates a webhook of a project without Git.
// A file without tokenHash keeps the webhook's token: tokens are made with
// the token button, not written by hand.
func (s *Server) saveWebhookDirect(w http.ResponseWriter, r *http.Request, ns string, existing *tfv1.Webhook, req SaveRequest) {
	next, ok := s.oneWebhook(w, gitsync.Source{Namespace: ns}, req.YAML)
	if !ok {
		return
	}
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
	if s.roleOfWebhook(r, next) != config.RoleAdmin {
		audit(r, "edit-webhook", target, "denied", "runbook", next.Spec.RunbookRef)
		writeError(w, http.StatusForbidden, "you are not an admin of runbook "+next.Spec.RunbookRef)
		return
	}
	if existing == nil {
		if err := s.Client.Create(r.Context(), next); err != nil {
			writeWebhookKubeError(w, r, err)
			return
		}
		audit(r, "create-webhook", target, "ok")
		writeJSON(w, http.StatusCreated, SaveResponse{Webhook: &startResponse{Namespace: ns, Name: next.Name}})
		return
	}
	if next.Name != existing.Name {
		writeError(w, http.StatusUnprocessableEntity, "renaming is not supported; create a new webhook instead")
		return
	}
	if next.Spec.TokenHash == "" {
		next.Spec.TokenHash = existing.Spec.TokenHash
	}
	existing.Labels, existing.Annotations, existing.Spec = next.Labels, next.Annotations, next.Spec
	if err := s.Client.Update(r.Context(), existing); err != nil {
		writeWebhookKubeError(w, r, err)
		return
	}
	audit(r, "edit-webhook", target, "ok")
	writeJSON(w, http.StatusOK, SaveResponse{Webhook: &startResponse{Namespace: ns, Name: next.Name}})
}

func writeWebhookKubeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case apierrors.IsAlreadyExists(err):
		writeError(w, http.StatusConflict, "a webhook with this name already exists")
	case apierrors.IsConflict(err):
		writeError(w, http.StatusConflict, "the webhook changed meanwhile; reload and try again")
	default:
		writeKubeError(w, r, err)
	}
}

// managed finds a webhook the user administers and that does not live in
// Git, where changes go through the file instead.
func (s *Server) managed(w http.ResponseWriter, r *http.Request, action string) (*tfv1.Webhook, bool) {
	wh, role, ok := s.webhook(w, r)
	if !ok {
		return nil, false
	}
	if role != config.RoleAdmin {
		audit(r, action, wh.Namespace+"/"+wh.Name, "denied")
		writeError(w, http.StatusForbidden, "only admins of the runbook can change its webhooks")
		return nil, false
	}
	if wh.Labels[tfv1.LabelGitSource] != "" {
		writeError(w, http.StatusConflict, "this webhook lives in Git: change "+wh.Annotations[tfv1.AnnotationGitPath]+" instead")
		return nil, false
	}
	return wh, true
}

func (s *Server) deleteWebhook(w http.ResponseWriter, r *http.Request) {
	wh, ok := s.managed(w, r, "delete-webhook")
	if !ok {
		return
	}
	if err := s.Client.Delete(r.Context(), wh); client.IgnoreNotFound(err) != nil {
		writeInternal(w, r, err)
		return
	}
	audit(r, "delete-webhook", wh.Namespace+"/"+wh.Name, "ok")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) suspendWebhook(suspend bool) http.HandlerFunc {
	action := "resume-webhook"
	if suspend {
		action = "suspend-webhook"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		wh, ok := s.managed(w, r, action)
		if !ok {
			return
		}
		patch := client.MergeFrom(wh.DeepCopy())
		wh.Spec.Suspend = suspend
		if err := s.Client.Patch(r.Context(), wh, patch); err != nil {
			writeInternal(w, r, err)
			return
		}
		audit(r, action, wh.Namespace+"/"+wh.Name, "ok")
		w.WriteHeader(http.StatusNoContent)
	}
}
