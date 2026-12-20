// Package web serves the taskfleets UI and the JSON API behind it.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/config"
	"github.com/kevinfinalboss/taskfleets/internal/controller"
	"github.com/kevinfinalboss/taskfleets/internal/executor"
	"github.com/kevinfinalboss/taskfleets/internal/params"
)

// +kubebuilder:rbac:groups=taskfleets.com,resources=runs,verbs=create
// +kubebuilder:rbac:groups=taskfleets.com,resources=schedules,verbs=get;list;watch;patch
// +kubebuilder:rbac:groups="",resources=pods/log,verbs=get

//go:embed all:dist
var dist embed.FS

// Server is the HTTP side of taskfleets.
type Server struct {
	Client client.Client
	Auth   *Auth
	// Access holds the grants that give users roles per project and folder.
	// Nil means each user's own role applies everywhere.
	Access *config.Config
	// GitHub opens pull requests for edits of synced runbooks; nil when no
	// GitHub App is configured.
	GitHub GitHub
	Logs   LogSource
	Addr   string

	// Reader reads Secrets straight from the API server, uncached.
	Reader client.Reader
	// Choices lists the choices of params with choicesFrom; nil turns them
	// off.
	Choices ChoiceLister
	// TokenNamespace holds the Secret with API token hashes: the namespace
	// taskfleets runs in. Empty turns API tokens off.
	TokenNamespace string

	// Audit keeps what people did, for the audit page. Optional.
	Audit *AuditLog

	// UI overrides the embedded frontend; tests use it.
	UI fs.FS
}

// Handler returns the routes of the API and the UI.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/me", s.me)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)

	mux.Handle("GET /api/projects", s.authed(s.listProjects))
	mux.Handle("POST /api/projects/{ns}/sync", s.authed(s.syncProject))
	mux.Handle("POST /api/projects/{ns}/runbooks", s.authed(s.createRunbook))
	mux.Handle("GET /api/runbooks/{ns}/{name}/source", s.authed(s.getSource))
	mux.Handle("PUT /api/runbooks/{ns}/{name}/source", s.authed(s.saveSource))
	mux.Handle("GET /api/runbooks", s.authed(s.listRunbooks))
	mux.Handle("GET /api/runbooks/{ns}/{name}", s.authed(s.getRunbook))
	mux.Handle("POST /api/runbooks/{ns}/{name}/runs", s.authed(s.startRun))
	mux.Handle("GET /api/runbooks/{ns}/{name}/params/{param}/choices", s.authed(s.paramChoices))
	mux.Handle("GET /api/runs", s.authed(s.listRuns))
	mux.Handle("GET /api/runs/{ns}/{name}", s.authed(s.getRun))
	mux.Handle("POST /api/runs/{ns}/{name}/rerun", s.authed(s.rerun))
	mux.Handle("GET /api/runs/{ns}/{name}/logs", s.authed(s.streamLogs))
	mux.Handle("POST /api/runs/{ns}/{name}/approve", s.authed(s.decide(true)))
	mux.Handle("POST /api/runs/{ns}/{name}/reject", s.authed(s.decide(false)))
	mux.Handle("POST /api/runs/{ns}/{name}/cancel", s.authed(s.cancel))
	mux.Handle("GET /api/approvals", s.authed(s.listApprovals))
	mux.Handle("GET /api/schedules", s.authed(s.listSchedules))
	mux.Handle("POST /api/schedules/{ns}/{name}/suspend", s.authed(s.suspend(true)))
	mux.Handle("POST /api/schedules/{ns}/{name}/resume", s.authed(s.suspend(false)))
	mux.Handle("GET /api/tokens", s.authed(s.listTokens))
	mux.Handle("POST /api/tokens", s.authed(s.createToken))
	mux.Handle("DELETE /api/tokens/{id}", s.authed(s.deleteToken))
	mux.Handle("GET /api/webhooks", s.authed(s.listWebhooks))
	mux.Handle("POST /api/webhooks/{ns}/{name}/token", s.authed(s.newWebhookToken))
	mux.Handle("POST /api/projects/{ns}/webhooks", s.authed(s.createWebhook))
	mux.Handle("GET /api/webhooks/{ns}/{name}/source", s.authed(s.getWebhookSource))
	mux.Handle("PUT /api/webhooks/{ns}/{name}/source", s.authed(s.saveWebhookSource))
	mux.Handle("DELETE /api/webhooks/{ns}/{name}", s.authed(s.deleteWebhook))
	mux.Handle("POST /api/webhooks/{ns}/{name}/suspend", s.authed(s.suspendWebhook(true)))
	mux.Handle("POST /api/webhooks/{ns}/{name}/resume", s.authed(s.suspendWebhook(false)))
	mux.HandleFunc("POST /hooks/{ns}/{name}", s.callHook)
	mux.Handle("GET /api/audit", s.authed(s.listAudit))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "no such API endpoint")
	})

	mux.Handle("/", s.ui())
	return securityHeaders(sameOrigin(s.withAudit(mux)))
}

// Start serves until ctx ends. It satisfies manager.Runnable, so the server
// runs alongside the controller.
func (s *Server) Start(ctx context.Context) error {
	srv := &http.Server{Addr: s.Addr, Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	logf.FromContext(ctx).Info("web UI listening", "addr", s.Addr, "demo", s.Auth.Demo)
	select {
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// NeedLeaderElection lets every replica serve the UI.
func (s *Server) NeedLeaderElection() bool { return false }

// ---------- session ----------

type meResponse struct {
	User string      `json:"user"`
	Role config.Role `json:"role"`
	Demo bool        `json:"demo"`
	// Tokens says whether the user can make API tokens.
	Tokens bool `json:"tokens"`
	// Audit says whether the user can read some of the audit log.
	Audit bool `json:"audit"`
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	user, ok := s.Auth.User(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "log in to continue")
		return
	}
	writeJSON(w, http.StatusOK, meResponse{User: user.Name, Role: user.Role, Demo: s.Auth.Demo, Tokens: s.tokensEnabled(),
		Audit: s.Audit != nil && s.canAudit(user)})
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if !readJSON(w, r, &req) {
		return
	}
	if s.Auth.Demo {
		writeJSON(w, http.StatusOK, meResponse{User: visitor, Role: config.RoleAdmin, Demo: true})
		return
	}
	user, ok := s.Auth.Check(req.Username, req.Password)
	if !ok {
		audit(r, "login", "", "denied", "username", req.Username)
		// slows down password guessing
		time.Sleep(500 * time.Millisecond)
		writeError(w, http.StatusUnauthorized, "wrong username or password")
		return
	}
	s.Auth.Issue(w, r, user.Name)
	audit(r, "login", "", "ok", "user", user.Name)
	writeJSON(w, http.StatusOK, meResponse{User: user.Name, Role: user.Role, Tokens: s.tokensEnabled()})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	s.Auth.Clear(w, r)
	w.WriteHeader(http.StatusNoContent)
}

type userKey struct{}

// authed lets in requests with a session cookie, or with a personal API
// token as a Bearer token.
func (s *Server) authed(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if tok := bearer(r); tok != "" {
			user, ok := s.tokenUser(ctx, tok)
			if !ok {
				writeError(w, http.StatusUnauthorized, "the API token is wrong, revoked or its user no longer exists")
				return
			}
			ctx = context.WithValue(ctx, viaTokenKey{}, true)
			h(w, r.WithContext(context.WithValue(ctx, userKey{}, user)))
			return
		}
		user, ok := s.Auth.User(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "log in to continue")
			return
		}
		h(w, r.WithContext(context.WithValue(ctx, userKey{}, user)))
	})
}

func userOf(r *http.Request) config.User {
	u, _ := r.Context().Value(userKey{}).(config.User)
	return u
}

// ---------- runbooks ----------

// RunbookSummary is a runbook in the catalog.
type RunbookSummary struct {
	Namespace   string `json:"namespace"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Folder      string `json:"folder,omitempty"`
	// GitPath is the file the runbook comes from, for synced projects.
	GitPath      string        `json:"gitPath,omitempty"`
	Tags         []string      `json:"tags"`
	ParamCount   int           `json:"paramCount"`
	LastRunName  string        `json:"lastRunName,omitempty"`
	LastRunPhase tfv1.RunPhase `json:"lastRunPhase,omitempty"`
}

// RunbookGit is where in Git a runbook lives.
type RunbookGit struct {
	Source string `json:"source"`
	Path   string `json:"path"`
	URL    string `json:"url"`
	Commit string `json:"commit,omitempty"`
}

// RunbookDetail is a runbook with what the run form needs.
type RunbookDetail struct {
	RunbookSummary
	Params             []tfv1.Param `json:"params"`
	Script             string       `json:"script,omitempty"`
	Command            []string     `json:"command,omitempty"`
	Image              string       `json:"image,omitempty"`
	ServiceAccountName string       `json:"serviceAccountName,omitempty"`
	TimeoutSeconds     int64        `json:"timeoutSeconds"`
	HistoryLimit       int32        `json:"historyLimit"`
	Runs               []RunSummary `json:"runs"`
	Steps              []tfv1.Step  `json:"steps"`
	// Env lists the runbook's variables; secret ones show where they come
	// from, never their value.
	Env      []tfv1.EnvVar    `json:"env"`
	Webhooks []WebhookSummary `json:"webhooks"`

	Approval    *tfv1.ApprovalPolicy `json:"approval,omitempty"`
	Concurrency *tfv1.Concurrency    `json:"concurrency,omitempty"`
	Notify      []tfv1.Notification  `json:"notify"`
	Schedules   []ScheduleSummary    `json:"schedules"`
	CanRun      bool                 `json:"canRun"`
	CanEdit     bool                 `json:"canEdit"`
	// Git says where the runbook lives, when it is synced.
	Git *RunbookGit `json:"git,omitempty"`
}

func summarize(rb *tfv1.Runbook) RunbookSummary {
	tags := rb.Spec.Tags
	if tags == nil {
		tags = []string{}
	}
	return RunbookSummary{
		Namespace:    rb.Namespace,
		Name:         rb.Name,
		Description:  rb.Spec.Description,
		Folder:       rb.Spec.Folder,
		GitPath:      rb.Annotations[tfv1.AnnotationGitPath],
		Tags:         tags,
		ParamCount:   len(rb.Spec.Params),
		LastRunName:  rb.Status.LastRunName,
		LastRunPhase: rb.Status.LastRunPhase,
	}
}

func (s *Server) listRunbooks(w http.ResponseWriter, r *http.Request) {
	var list tfv1.RunbookList
	if err := s.Client.List(r.Context(), &list); err != nil {
		writeInternal(w, r, err)
		return
	}
	out := make([]RunbookSummary, 0, len(list.Items))
	for i := range list.Items {
		if s.roleFor(r, &list.Items[i]).CanSee() {
			out = append(out, summarize(&list.Items[i]))
		}
	}
	slices.SortFunc(out, func(a, b RunbookSummary) int {
		return strings.Compare(a.Namespace+"/"+a.Name, b.Namespace+"/"+b.Name)
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getRunbook(w http.ResponseWriter, r *http.Request) {
	rb, ok := s.runbook(w, r)
	if !ok {
		return
	}
	role := s.roleFor(r, rb)
	runs, err := s.runs(r, client.InNamespace(rb.Namespace),
		client.MatchingLabels{executor.LabelRunbook: rb.Name})
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	schedules, err := s.schedules(r, client.InNamespace(rb.Namespace))
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	schedules = slices.DeleteFunc(schedules, func(sc ScheduleSummary) bool { return sc.Runbook != rb.Name })
	notifyRules := rb.Spec.Notify
	if notifyRules == nil {
		notifyRules = []tfv1.Notification{}
	}
	detail := RunbookDetail{
		Approval:           rb.Spec.Approval,
		Concurrency:        rb.Spec.Concurrency,
		Notify:             notifyRules,
		Schedules:          schedules,
		CanRun:             role.CanRun(),
		CanEdit:            role == config.RoleAdmin,
		RunbookSummary:     summarize(rb),
		Params:             rb.Spec.Params,
		Command:            rb.Spec.Command,
		Image:              rb.Spec.Image,
		ServiceAccountName: rb.Spec.ServiceAccountName,
		TimeoutSeconds:     rb.Spec.TimeoutSeconds,
		HistoryLimit:       rb.Spec.HistoryLimit,
		Runs:               runs,
		Steps:              rb.Spec.Steps,
		Env:                rb.Spec.Env,
	}
	if detail.Steps == nil {
		detail.Steps = []tfv1.Step{}
	}
	if detail.Env == nil {
		detail.Env = []tfv1.EnvVar{}
	}
	hooks, err := s.webhooks(r, client.InNamespace(rb.Namespace))
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	detail.Webhooks = slices.DeleteFunc(hooks, func(h WebhookSummary) bool { return h.Runbook != rb.Name })
	if detail.Params == nil {
		detail.Params = []tfv1.Param{}
	}
	if rb.Spec.Script != nil {
		detail.Script = *rb.Spec.Script
	}
	if src := rb.Labels[tfv1.LabelGitSource]; src != "" {
		var gs tfv1.GitSource
		if err := s.Client.Get(r.Context(), client.ObjectKey{Namespace: rb.Namespace, Name: src}, &gs); err == nil {
			file := rb.Annotations[tfv1.AnnotationGitPath]
			detail.Git = &RunbookGit{Source: src, Path: file, URL: fileURL(&gs, file), Commit: rb.Annotations[tfv1.AnnotationGitCommit]}
		}
		// edits go through pull requests, which need the GitHub App
		detail.CanEdit = detail.CanEdit && s.GitHub != nil
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) runbook(w http.ResponseWriter, r *http.Request) (*tfv1.Runbook, bool) {
	var rb tfv1.Runbook
	key := client.ObjectKey{Namespace: r.PathValue("ns"), Name: r.PathValue("name")}
	if err := s.Client.Get(r.Context(), key, &rb); err != nil {
		if apierrors.IsNotFound(err) {
			writeError(w, http.StatusNotFound, fmt.Sprintf("runbook %s/%s does not exist", key.Namespace, key.Name))
		} else {
			writeInternal(w, r, err)
		}
		return nil, false
	}
	if !s.roleFor(r, &rb).CanSee() {
		writeError(w, http.StatusNotFound, fmt.Sprintf("runbook %s/%s does not exist", key.Namespace, key.Name))
		return nil, false
	}
	return &rb, true
}

type startRequest struct {
	Params map[string]string `json:"params"`
	// SecretParams are the values of secret params. They go to a Secret
	// owned by the run, never into the run itself.
	SecretParams map[string]string `json:"secretParams"`
}

type startResponse struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

func (s *Server) startRun(w http.ResponseWriter, r *http.Request) {
	rb, ok := s.runbook(w, r)
	if !ok {
		return
	}
	if !s.roleFor(r, rb).CanRun() {
		audit(r, "run", rb.Namespace+"/"+rb.Name, "denied")
		writeError(w, http.StatusForbidden, "your role can see this runbook but not run it")
		return
	}
	var req startRequest
	if !readJSON(w, r, &req) {
		return
	}
	s.create(w, r, rb, req.Params, req.SecretParams)
}

// invalidRun is a run the runbook would refuse; the caller can fix it.
type invalidRun struct{ msg string }

func (e invalidRun) Error() string { return e.msg }

// newRun describes a run of rb, checking the params up front, so a form can
// show the problems instead of creating a run that fails at once.
func newRun(rb *tfv1.Runbook, values, secrets map[string]string, by, trigger string) (*tfv1.Run, map[string]string, error) {
	var problems []string
	if _, err := params.Resolve(rb.Spec.Params, values); err != nil {
		problems = append(problems, err.Error())
	}
	secrets = nonEmpty(secrets)
	if err := checkSecretValues(rb, secrets); err != nil {
		problems = append(problems, err.Error())
	}
	if len(problems) > 0 {
		return nil, nil, invalidRun{strings.Join(problems, "; ")}
	}
	run := &tfv1.Run{
		ObjectMeta: metav1.ObjectMeta{
			Name:      runName(rb.Name),
			Namespace: rb.Namespace,
			Labels: map[string]string{
				executor.LabelRunbook:   rb.Name,
				executor.LabelManagedBy: executor.ManagedBy,
			},
		},
		Spec: tfv1.RunSpec{RunbookRef: rb.Name, Params: values, RequestedBy: by, Trigger: trigger},
	}
	if len(secrets) > 0 {
		names := make([]string, 0, len(secrets))
		for k := range secrets {
			names = append(names, k)
		}
		slices.Sort(names)
		run.Spec.SecretParams = &tfv1.SecretParams{SecretName: run.Name + "-params", Names: names}
	}
	return run, secrets, nil
}

// save creates the run and, after it, the Secret with its secret params,
// owned by the run. The controller waits for the Secret's pods to find it;
// if it cannot be made, the run goes away again.
func (s *Server) save(ctx context.Context, run *tfv1.Run, secrets map[string]string) error {
	for range 3 {
		err := s.Client.Create(ctx, run)
		if apierrors.IsAlreadyExists(err) {
			// a name taken by chance: pick another
			run.Name = runName(run.Spec.RunbookRef)
			if run.Spec.SecretParams != nil {
				run.Spec.SecretParams.SecretName = run.Name + "-params"
			}
			continue
		}
		if err != nil {
			return err
		}
		if run.Spec.SecretParams == nil {
			return nil
		}
		if err := s.Client.Create(ctx, secretFor(run, secrets)); err != nil {
			_ = s.Client.Delete(ctx, run)
			return fmt.Errorf("saving the secret params: %w", err)
		}
		return nil
	}
	return errors.New("could not pick a free name for the run")
}

// create starts a run for a person.
func (s *Server) create(w http.ResponseWriter, r *http.Request, rb *tfv1.Runbook, values, secrets map[string]string) {
	problem, err := s.childProblem(r, rb)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	if problem != "" {
		audit(r, "run", rb.Namespace+"/"+rb.Name, "denied", "why", problem)
		writeError(w, http.StatusForbidden, "you cannot run this runbook: "+problem)
		return
	}
	run, secrets, err := newRun(rb, values, secrets, userOf(r).Name, "")
	if err == nil {
		err = s.checkDynamicChoices(r.Context(), rb, values)
	}
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if c := rb.Spec.Concurrency; c != nil && c.Policy == tfv1.RunsForbid {
		// the controller would fail it at once; say so now instead
		blocker, err := controller.Blocker(r.Context(), s.Client, rb, run)
		if err != nil {
			writeInternal(w, r, err)
			return
		}
		if blocker != nil {
			writeError(w, http.StatusConflict, "run "+blocker.Name+" of this runbook is still going, and it runs one at a time")
			return
		}
	}
	if err := s.save(r.Context(), run, secrets); err != nil {
		writeInternal(w, r, err)
		return
	}
	audit(r, "run", run.Namespace+"/"+run.Name, "ok", "runbook", rb.Name)
	writeJSON(w, http.StatusCreated, startResponse{Namespace: run.Namespace, Name: run.Name})
}

// ---------- runs ----------

// RunSummary is a run in a list.
type RunSummary struct {
	Namespace      string        `json:"namespace"`
	Name           string        `json:"name"`
	Runbook        string        `json:"runbook"`
	Phase          tfv1.RunPhase `json:"phase"`
	Reason         string        `json:"reason,omitempty"`
	RequestedBy    string        `json:"requestedBy,omitempty"`
	Trigger        string        `json:"trigger,omitempty"`
	CreatedAt      time.Time     `json:"createdAt"`
	StartTime      *time.Time    `json:"startTime,omitempty"`
	CompletionTime *time.Time    `json:"completionTime,omitempty"`
}

// RunDetail is one run with everything the run page shows.
type RunDetail struct {
	RunSummary
	Params   map[string]string `json:"params"`
	Message  string            `json:"message,omitempty"`
	ExitCode *int32            `json:"exitCode,omitempty"`
	PodName  string            `json:"podName,omitempty"`
	// Steps of the run, in order; one, named main, for runbooks without.
	Steps []tfv1.StepStatus `json:"steps"`
	// SecretParams names the secret params the run was given.
	SecretParams []string        `json:"secretParams,omitempty"`
	Parent       *tfv1.ParentRun `json:"parent,omitempty"`

	Approval         *tfv1.Decision      `json:"approval,omitempty"`
	Cancel           *tfv1.CancelRequest `json:"cancel,omitempty"`
	RequiresApproval bool                `json:"requiresApproval"`
	CanApprove       bool                `json:"canApprove"`
	CanCancel        bool                `json:"canCancel"`
	CanRerun         bool                `json:"canRerun"`
}

func summarizeRun(run *tfv1.Run) RunSummary {
	phase := run.Status.Phase
	if phase == "" {
		phase = tfv1.RunPending
	}
	return RunSummary{
		Namespace:      run.Namespace,
		Name:           run.Name,
		Runbook:        run.Spec.RunbookRef,
		Phase:          phase,
		Reason:         run.Status.Reason,
		RequestedBy:    run.Spec.RequestedBy,
		Trigger:        run.Spec.Trigger,
		CreatedAt:      run.CreationTimestamp.Time,
		StartTime:      timePtr(run.Status.StartTime),
		CompletionTime: timePtr(run.Status.CompletionTime),
	}
}

func timePtr(t *metav1.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := t.Time
	return &v
}

// runs lists the runs the user may see.
func (s *Server) runs(r *http.Request, opts ...client.ListOption) ([]RunSummary, error) {
	var list tfv1.RunList
	if err := s.Client.List(r.Context(), &list, opts...); err != nil {
		return nil, err
	}
	f, err := s.folders(r.Context())
	if err != nil {
		return nil, err
	}
	out := make([]RunSummary, 0, len(list.Items))
	for i := range list.Items {
		run := &list.Items[i]
		if s.roleForRunbookRef(r, f, run.Namespace, run.Spec.RunbookRef).CanSee() {
			out = append(out, summarizeRun(run))
		}
	}
	// newest first
	slices.SortFunc(out, func(a, b RunSummary) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out, nil
}

func (s *Server) listRuns(w http.ResponseWriter, r *http.Request) {
	var opts []client.ListOption
	if ns := r.URL.Query().Get("namespace"); ns != "" {
		opts = append(opts, client.InNamespace(ns))
	}
	if rb := r.URL.Query().Get("runbook"); rb != "" {
		opts = append(opts, client.MatchingLabels{executor.LabelRunbook: rb})
	}
	runs, err := s.runs(r, opts...)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	if phase := tfv1.RunPhase(r.URL.Query().Get("phase")); phase != "" {
		runs = slices.DeleteFunc(runs, func(run RunSummary) bool { return run.Phase != phase })
	}
	writeJSON(w, http.StatusOK, runs)
}

func (s *Server) run(w http.ResponseWriter, r *http.Request) (*tfv1.Run, bool) {
	var run tfv1.Run
	key := client.ObjectKey{Namespace: r.PathValue("ns"), Name: r.PathValue("name")}
	if err := s.Client.Get(r.Context(), key, &run); err != nil {
		if apierrors.IsNotFound(err) {
			writeError(w, http.StatusNotFound, fmt.Sprintf("run %s/%s does not exist", key.Namespace, key.Name))
		} else {
			writeInternal(w, r, err)
		}
		return nil, false
	}
	return &run, true
}

func (s *Server) getRun(w http.ResponseWriter, r *http.Request) {
	run, ok := s.run(w, r)
	if !ok {
		return
	}
	p := run.Spec.Params
	if p == nil {
		p = map[string]string{}
	}
	rb, role, ok := s.runVisible(w, r, run)
	if !ok {
		return
	}
	user := userOf(r)
	writeJSON(w, http.StatusOK, RunDetail{
		RunSummary:       summarizeRun(run),
		Params:           p,
		Message:          run.Status.Message,
		ExitCode:         run.Status.ExitCode,
		PodName:          run.Status.PodName,
		Steps:            stepsOrEmpty(run),
		SecretParams:     secretNames(run),
		Parent:           run.Spec.Parent,
		Approval:         run.Spec.Approval,
		Cancel:           run.Spec.Cancel,
		RequiresApproval: rb != nil && rb.Spec.Approval != nil && rb.Spec.Approval.Required,
		CanApprove:       s.canApprove(user, role, run, rb) == nil,
		CanCancel:        s.canCancel(user, role, run) == nil,
		CanRerun:         role.CanRun() && rb != nil && run.Spec.SecretParams == nil,
	})
}

func stepsOrEmpty(run *tfv1.Run) []tfv1.StepStatus {
	if steps := viewSteps(run); steps != nil {
		return steps
	}
	return []tfv1.StepStatus{}
}

func secretNames(run *tfv1.Run) []string {
	if run.Spec.SecretParams == nil {
		return nil
	}
	return run.Spec.SecretParams.Names
}

func (s *Server) rerun(w http.ResponseWriter, r *http.Request) {
	run, ok := s.run(w, r)
	if !ok {
		return
	}
	rb, role, ok := s.runVisible(w, r, run)
	if !ok {
		return
	}
	if rb == nil {
		writeError(w, http.StatusNotFound, "the runbook of this run no longer exists")
		return
	}
	if !role.CanRun() {
		audit(r, "rerun", run.Namespace+"/"+run.Name, "denied")
		writeError(w, http.StatusForbidden, "your role can see this run but not start it again")
		return
	}
	if run.Spec.SecretParams != nil {
		writeError(w, http.StatusConflict, "this run had secret params, which are not kept for reruns; start a new run and enter them again")
		return
	}
	s.create(w, r, rb, run.Spec.Params, nil)
}

// streamLogs sends the run's log lines as server-sent events: "line" for each
// line, then "end" when the run is over, or "gone" when the logs were removed.
func (s *Server) streamLogs(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming is not supported")
		return
	}
	run, ok := s.run(w, r)
	if !ok {
		return
	}
	if _, _, ok := s.runVisible(w, r, run); !ok {
		return
	}
	key := client.ObjectKey{Namespace: run.Namespace, Name: run.Name}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	send := func(event, data string) {
		data, _ = jsonString(data)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
		flusher.Flush()
	}
	err := s.Logs.Stream(r.Context(), key, r.URL.Query().Get("step"), func(line string) { send("line", line) })
	switch {
	case errors.Is(err, ErrLogsGone), errors.Is(err, ErrNoStep):
		send("gone", err.Error())
	case err != nil && r.Context().Err() == nil:
		logf.FromContext(r.Context()).Error(err, "streaming logs", "run", key.String())
		send("gone", "could not read the logs of this run")
	default:
		send("end", "")
	}
}

func jsonString(s string) (string, error) {
	b, err := json.Marshal(s)
	return string(b), err
}

// ---------- UI ----------

func (s *Server) ui() http.Handler {
	files := s.UI
	if files == nil {
		sub, err := fs.Sub(dist, "dist")
		if err != nil {
			panic(err)
		}
		files = sub
	}
	fileServer := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path != "" {
			if info, err := fs.Stat(files, path); err == nil && !info.IsDir() {
				if strings.HasPrefix(path, "assets/") {
					// file names carry a content hash
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		// any other path is a route of the single-page app
		index, err := fs.ReadFile(files, "index.html")
		if err != nil {
			http.Error(w, "the UI is not built: run `make ui`", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}

// ---------- helpers ----------

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// sameOrigin rejects state-changing requests coming from other sites. Together
// with SameSite cookies and JSON-only bodies this protects against CSRF.
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
				writeError(w, http.StatusForbidden, "cross-site requests are not allowed")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "send JSON")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

type errorResponse struct {
	Error string `json:"error"`
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, errorResponse{Error: msg})
}

func writeInternal(w http.ResponseWriter, r *http.Request, err error) {
	logf.FromContext(r.Context()).Error(err, "request failed", "path", r.URL.Path)
	writeError(w, http.StatusInternalServerError, "something went wrong; check the taskfleets logs")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
