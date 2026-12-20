package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/jsonpath"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/config"
	"github.com/kevinfinalboss/taskfleets/internal/executor"
	"github.com/kevinfinalboss/taskfleets/internal/tokens"
)

// +kubebuilder:rbac:groups=taskfleets.com,resources=webhooks,verbs=get;list;watch;patch
// +kubebuilder:rbac:groups=taskfleets.com,resources=webhooks/status,verbs=get;update;patch

// LabelWebhook marks the runs a webhook started.
const LabelWebhook = "taskfleets.com/webhook"

// maxRunsPerCall caps the runs one call can start, ForEach or not.
const maxRunsPerCall = 10

// WebhookSummary is a webhook as the UI shows it.
type WebhookSummary struct {
	Namespace         string                  `json:"namespace"`
	Name              string                  `json:"name"`
	Runbook           string                  `json:"runbook"`
	Path              string                  `json:"path"`
	Params            []tfv1.WebhookParam     `json:"params"`
	ForEach           string                  `json:"forEach,omitempty"`
	ConcurrencyPolicy tfv1.WebhookConcurrency `json:"concurrencyPolicy"`
	Suspended         bool                    `json:"suspended"`
	HasToken          bool                    `json:"hasToken"`
	LastCallTime      *time.Time              `json:"lastCallTime,omitempty"`
	LastRunName       string                  `json:"lastRunName,omitempty"`
	Message           string                  `json:"message,omitempty"`
	// GitPath is the file the webhook comes from, for synced projects;
	// its token hash is changed in Git, not here.
	GitPath   string `json:"gitPath,omitempty"`
	CanManage bool   `json:"canManage"`
}

func hookPath(ns, name string) string {
	return "/hooks/" + ns + "/" + name
}

// webhooks lists the webhooks whose runbook the user may see.
func (s *Server) webhooks(r *http.Request, opts ...client.ListOption) ([]WebhookSummary, error) {
	var list tfv1.WebhookList
	if err := s.Client.List(r.Context(), &list, opts...); err != nil {
		return nil, err
	}
	f, err := s.folders(r.Context())
	if err != nil {
		return nil, err
	}
	out := make([]WebhookSummary, 0, len(list.Items))
	for i := range list.Items {
		wh := &list.Items[i]
		role := s.roleForRunbookRef(r, f, wh.Namespace, wh.Spec.RunbookRef)
		if !role.CanSee() {
			continue
		}
		params := wh.Spec.Params
		if params == nil {
			params = []tfv1.WebhookParam{}
		}
		policy := wh.Spec.ConcurrencyPolicy
		if policy == "" {
			policy = tfv1.WebhookForbid
		}
		out = append(out, WebhookSummary{
			Namespace: wh.Namespace, Name: wh.Name, Runbook: wh.Spec.RunbookRef,
			Path: hookPath(wh.Namespace, wh.Name), Params: params, ForEach: wh.Spec.ForEach,
			ConcurrencyPolicy: policy, Suspended: wh.Spec.Suspend, HasToken: wh.Spec.TokenHash != "",
			LastCallTime: timePtr(wh.Status.LastCallTime), LastRunName: wh.Status.LastRunName,
			Message: wh.Status.Message, GitPath: wh.Annotations[tfv1.AnnotationGitPath],
			CanManage: role == config.RoleAdmin,
		})
	}
	slices.SortFunc(out, func(a, b WebhookSummary) int {
		return strings.Compare(a.Namespace+"/"+a.Name, b.Namespace+"/"+b.Name)
	})
	return out, nil
}

func (s *Server) listWebhooks(w http.ResponseWriter, r *http.Request) {
	var opts []client.ListOption
	if ns := r.URL.Query().Get("namespace"); ns != "" {
		opts = append(opts, client.InNamespace(ns))
	}
	hooks, err := s.webhooks(r, opts...)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, hooks)
}

// TokenResponse carries a new webhook token. It is shown once.
type TokenResponse struct {
	Token string `json:"token"`
	Hash  string `json:"hash"`
	// Applied is false for webhooks synced from Git: the hash goes in the
	// file, by a commit, before the token works.
	Applied bool `json:"applied"`
}

// newWebhookToken makes a token for a webhook and, unless the webhook comes
// from Git, sets its hash at once. The old token stops working.
func (s *Server) newWebhookToken(w http.ResponseWriter, r *http.Request) {
	var wh tfv1.Webhook
	key := client.ObjectKey{Namespace: r.PathValue("ns"), Name: r.PathValue("name")}
	notFound := fmt.Sprintf("webhook %s/%s does not exist", key.Namespace, key.Name)
	if err := s.Client.Get(r.Context(), key, &wh); err != nil {
		if apierrors.IsNotFound(err) {
			writeError(w, http.StatusNotFound, notFound)
		} else {
			writeInternal(w, r, err)
		}
		return
	}
	f, err := s.folders(r.Context())
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	role := s.roleForRunbookRef(r, f, wh.Namespace, wh.Spec.RunbookRef)
	if !role.CanSee() {
		writeError(w, http.StatusNotFound, notFound)
		return
	}
	target := key.Namespace + "/" + key.Name
	if role != config.RoleAdmin {
		audit(r, "webhook-token", target, "denied")
		writeError(w, http.StatusForbidden, "only admins can make webhook tokens")
		return
	}
	tok := tokens.NewSecret()
	resp := TokenResponse{Token: tok, Hash: tokens.Hash(tok)}
	if wh.Labels[tfv1.LabelGitSource] == "" {
		patch := client.MergeFrom(wh.DeepCopy())
		wh.Spec.TokenHash = resp.Hash
		if err := s.Client.Patch(r.Context(), &wh, patch); err != nil {
			writeInternal(w, r, err)
			return
		}
		resp.Applied = true
	}
	audit(r, "webhook-token", target, "ok", "applied", resp.Applied)
	writeJSON(w, http.StatusOK, resp)
}

// HookResponse says what a call started.
type HookResponse struct {
	Runs    []startResponse `json:"runs"`
	Skipped []string        `json:"skipped"`
}

// callHook starts runs for a call of a webhook. The caller proves itself
// with the webhook's token, as a Bearer token or a token query parameter;
// no session is involved.
func (s *Server) callHook(w http.ResponseWriter, r *http.Request) {
	key := client.ObjectKey{Namespace: r.PathValue("ns"), Name: r.PathValue("name")}
	token := bearer(r)
	if token == "" {
		token = r.URL.Query().Get("token")
	}
	var wh tfv1.Webhook
	err := s.Client.Get(r.Context(), key, &wh)
	if err != nil && !apierrors.IsNotFound(err) {
		writeInternal(w, r, err)
		return
	}
	// the same answer for a missing webhook and a wrong token, so callers
	// cannot find webhooks by trying names
	if err != nil || !tokens.Matches(token, wh.Spec.TokenHash) {
		hookAudit(r, key, "denied", "why", "unknown webhook or wrong token")
		writeError(w, http.StatusUnauthorized, "unknown webhook or wrong token")
		return
	}
	if wh.Spec.Suspend {
		writeError(w, http.StatusConflict, "this webhook is suspended")
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "the body is larger than 1 MiB")
		return
	}
	var doc any
	if len(bytes.TrimSpace(body)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		if err := dec.Decode(&doc); err != nil {
			writeError(w, http.StatusBadRequest, "the body is not JSON: "+err.Error())
			return
		}
	}

	var rb tfv1.Runbook
	if err := s.Client.Get(r.Context(), client.ObjectKey{Namespace: wh.Namespace, Name: wh.Spec.RunbookRef}, &rb); err != nil {
		if apierrors.IsNotFound(err) {
			s.hookStatus(r, &wh, "", "runbook "+wh.Spec.RunbookRef+" does not exist")
			writeError(w, http.StatusUnprocessableEntity, "runbook "+wh.Spec.RunbookRef+" does not exist")
			return
		}
		writeInternal(w, r, err)
		return
	}

	items := []any{doc}
	if wh.Spec.ForEach != "" {
		if items, err = find(wh.Spec.ForEach, doc); err != nil {
			s.hookStatus(r, &wh, "", "forEach: "+err.Error())
			writeError(w, http.StatusUnprocessableEntity, "forEach: "+err.Error())
			return
		}
	}

	resp := HookResponse{Runs: []startResponse{}, Skipped: []string{}}
	var running []tfv1.Run
	if wh.Spec.ConcurrencyPolicy != tfv1.WebhookAllow {
		if running, err = s.unfinished(r, &wh); err != nil {
			writeInternal(w, r, err)
			return
		}
	}
	var problems []string
	for i, item := range items {
		if len(resp.Runs) == maxRunsPerCall {
			resp.Skipped = append(resp.Skipped, fmt.Sprintf("%d more items: a call starts at most %d runs", len(items)-i, maxRunsPerCall))
			break
		}
		values, err := hookParams(wh.Spec.Params, item)
		if err != nil {
			problems = append(problems, fmt.Sprintf("item %d: %v", i, err))
			continue
		}
		if slices.ContainsFunc(running, func(run tfv1.Run) bool { return maps.Equal(run.Spec.Params, values) }) {
			resp.Skipped = append(resp.Skipped, fmt.Sprintf("item %d: a run with the same params is still going", i))
			continue
		}
		run, _, err := newRun(&rb, values, nil, "webhook:"+wh.Name, "webhook "+wh.Name)
		if err == nil {
			err = s.checkDynamicChoices(r.Context(), &rb, values)
		}
		if err != nil {
			problems = append(problems, fmt.Sprintf("item %d: %v", i, err))
			continue
		}
		run.Labels[LabelWebhook] = wh.Name
		if err := s.save(r.Context(), run, nil); err != nil {
			writeInternal(w, r, err)
			return
		}
		running = append(running, *run)
		resp.Runs = append(resp.Runs, startResponse{Namespace: run.Namespace, Name: run.Name})
		hookAudit(r, key, "ok", "run", run.Name)
	}
	resp.Skipped = append(resp.Skipped, problems...)

	last := ""
	if n := len(resp.Runs); n > 0 {
		last = resp.Runs[n-1].Name
	}
	msg := ""
	if len(resp.Runs) == 0 {
		msg = "started nothing"
		if len(resp.Skipped) > 0 {
			msg += ": " + strings.Join(resp.Skipped, "; ")
		}
	}
	s.hookStatus(r, &wh, last, msg)
	if len(resp.Runs) == 0 && len(problems) > 0 {
		writeError(w, http.StatusUnprocessableEntity, strings.Join(problems, "; "))
		return
	}
	status := http.StatusAccepted
	if len(resp.Runs) == 0 {
		status = http.StatusOK
	}
	writeJSON(w, status, resp)
}

func hookAudit(r *http.Request, key client.ObjectKey, outcome string, kv ...any) {
	audit(r, "webhook", key.Namespace+"/"+key.Name, outcome, kv...)
}

// unfinished lists the webhook's runs that are still going.
func (s *Server) unfinished(r *http.Request, wh *tfv1.Webhook) ([]tfv1.Run, error) {
	var list tfv1.RunList
	if err := s.Client.List(r.Context(), &list, client.InNamespace(wh.Namespace),
		client.MatchingLabels{LabelWebhook: wh.Name, executor.LabelRunbook: wh.Spec.RunbookRef}); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(list.Items, func(run tfv1.Run) bool { return run.Status.Phase.Finished() }), nil
}

// hookStatus records the call on the webhook. A failure is only logged: the
// runs were started either way.
func (s *Server) hookStatus(r *http.Request, wh *tfv1.Webhook, lastRun, msg string) {
	patch := client.MergeFrom(wh.DeepCopy())
	now := metav1.Now()
	wh.Status.LastCallTime = &now
	if lastRun != "" {
		wh.Status.LastRunName = lastRun
	}
	wh.Status.Message = msg
	if err := s.Client.Status().Patch(r.Context(), wh, patch); err != nil {
		logf.FromContext(r.Context()).Error(err, "recording a webhook call", "webhook", wh.Namespace+"/"+wh.Name)
	}
}

// hookParams reads the params of one run from the body or one item of it.
func hookParams(specs []tfv1.WebhookParam, item any) (map[string]string, error) {
	values := map[string]string{}
	for _, p := range specs {
		if p.Value != nil {
			values[p.Name] = *p.Value
			continue
		}
		found, err := find(p.From, item)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		switch len(found) {
		case 0:
			// a missing value is left out: the param's default or
			// required check decides
			continue
		case 1:
		default:
			return nil, fmt.Errorf("%s: %s matches %d values, not one", p.Name, p.From, len(found))
		}
		v, err := scalar(found[0])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		values[p.Name] = v
	}
	return values, nil
}

// find runs a JSONPath such as {.alerts[*]} on a decoded JSON document.
func find(path string, doc any) ([]any, error) {
	if !strings.Contains(path, "{") {
		path = "{" + path + "}"
	}
	jp := jsonpath.New("hook").AllowMissingKeys(true)
	if err := jp.Parse(path); err != nil {
		return nil, fmt.Errorf("invalid JSONPath %s: %w", path, err)
	}
	if doc == nil {
		return nil, nil
	}
	results, err := jp.FindResults(doc)
	if err != nil {
		return nil, err
	}
	var out []any
	for _, set := range results {
		for _, v := range set {
			if v.IsValid() && v.CanInterface() {
				out = append(out, v.Interface())
			}
		}
	}
	return out, nil
}

func scalar(v any) (string, error) {
	switch x := v.(type) {
	case string:
		return x, nil
	case json.Number:
		return x.String(), nil
	case bool:
		return fmt.Sprint(x), nil
	case nil:
		return "", nil
	}
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Map || rv.Kind() == reflect.Slice {
		return "", errors.New("the value is an object or a list, not text")
	}
	return fmt.Sprint(v), nil
}

// bearer is the token of an Authorization: Bearer header.
func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if tok, ok := strings.CutPrefix(h, "Bearer "); ok {
		return strings.TrimSpace(tok)
	}
	return ""
}
