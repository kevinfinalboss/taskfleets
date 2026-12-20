package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
)

// +kubebuilder:rbac:groups="",resources=serviceaccounts,verbs=impersonate

// ChoiceLister lists the names of objects as a service account sees them.
type ChoiceLister interface {
	Names(ctx context.Context, serviceAccount string, gvr schema.GroupVersionResource, namespace, labelSelector string) ([]string, error)
}

// ImpersonatingLister lists by impersonating the service account, so a
// runbook offers only what its own account may read. Results are kept for
// a few seconds, as forms ask again on each change.
type ImpersonatingLister struct {
	Config *rest.Config
	TTL    time.Duration

	mu    sync.Mutex
	cache map[string]cachedNames
}

type cachedNames struct {
	names []string
	err   error
	at    time.Time
}

// Names lists the objects; serviceAccount is namespace/name.
func (l *ImpersonatingLister) Names(ctx context.Context, serviceAccount string, gvr schema.GroupVersionResource, namespace, labelSelector string) ([]string, error) {
	key := strings.Join([]string{serviceAccount, gvr.String(), namespace, labelSelector}, "|")
	ttl := l.TTL
	if ttl == 0 {
		ttl = 10 * time.Second
	}
	l.mu.Lock()
	if c, ok := l.cache[key]; ok && time.Since(c.at) < ttl {
		l.mu.Unlock()
		return c.names, c.err
	}
	l.mu.Unlock()

	ns, name, _ := strings.Cut(serviceAccount, "/")
	cfg := rest.CopyConfig(l.Config)
	cfg.Impersonate = rest.ImpersonationConfig{UserName: "system:serviceaccount:" + ns + ":" + name}
	cfg.Timeout = 10 * time.Second
	client, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	var res dynamic.ResourceInterface = client.Resource(gvr)
	if namespace != "" {
		res = client.Resource(gvr).Namespace(namespace)
	}
	list, err := res.List(ctx, metav1.ListOptions{LabelSelector: labelSelector, Limit: 500})
	var names []string
	if err == nil {
		for _, item := range list.Items {
			names = append(names, item.GetName())
		}
		slices.Sort(names)
	}
	l.mu.Lock()
	if l.cache == nil {
		l.cache = map[string]cachedNames{}
	}
	l.cache[key] = cachedNames{names: names, err: err, at: time.Now()}
	l.mu.Unlock()
	return names, err
}

var (
	paramRef  = regexp.MustCompile(`\$\(params\.([a-z][a-z0-9-]*)\)`)
	nsPattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
)

// errNeedsParam means the choices depend on a param that has no value yet.
var errNeedsParam = errors.New("needs another param first")

// choicesOf lists the choices of a param with choicesFrom, given the values
// of the other params so far.
func (s *Server) choicesOf(ctx context.Context, rb *tfv1.Runbook, p tfv1.Param, values map[string]string) ([]string, error) {
	k := p.ChoicesFrom.Kubernetes
	if k == nil {
		return nil, errors.New("choicesFrom names no source")
	}
	if s.Choices == nil {
		return nil, errors.New("this taskfleets cannot list choices from the cluster")
	}
	if rb.Spec.ServiceAccountName == "" {
		return nil, errors.New("the runbook needs a serviceAccountName to list choices as")
	}
	var missing string
	ns := paramRef.ReplaceAllStringFunc(k.Namespace, func(m string) string {
		name := paramRef.FindStringSubmatch(m)[1]
		v := values[name]
		if v == "" {
			missing = name
		}
		return v
	})
	if missing != "" {
		return nil, fmt.Errorf("%w: choose %s", errNeedsParam, missing)
	}
	if ns != "" && !nsPattern.MatchString(ns) {
		return nil, fmt.Errorf("%q is not a namespace", ns)
	}
	gv, err := schema.ParseGroupVersion(orDefault(k.APIVersion, "v1"))
	if err != nil {
		return nil, err
	}
	names, err := s.Choices.Names(ctx, rb.Namespace+"/"+rb.Spec.ServiceAccountName, gv.WithResource(k.Resource), ns, k.LabelSelector)
	if err != nil {
		return nil, fmt.Errorf("listing %s as %s: %w", k.Resource, rb.Spec.ServiceAccountName, err)
	}
	return names, nil
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// ChoicesResponse is the choices of one param.
type ChoicesResponse struct {
	Choices []string `json:"choices"`
	// Waiting names the param to fill in first, when the choices depend on it.
	Waiting string `json:"waiting,omitempty"`
}

func (s *Server) paramChoices(w http.ResponseWriter, r *http.Request) {
	rb, ok := s.runbook(w, r)
	if !ok {
		return
	}
	if !s.roleFor(r, rb).CanRun() {
		writeError(w, http.StatusForbidden, "your role can see this runbook but not run it")
		return
	}
	i := slices.IndexFunc(rb.Spec.Params, func(p tfv1.Param) bool { return p.Name == r.PathValue("param") })
	if i < 0 || rb.Spec.Params[i].ChoicesFrom == nil {
		writeError(w, http.StatusNotFound, "this param has no choices to list")
		return
	}
	values := map[string]string{}
	for k, v := range r.URL.Query() {
		values[k] = v[0]
	}
	names, err := s.choicesOf(r.Context(), rb, rb.Spec.Params[i], values)
	if errors.Is(err, errNeedsParam) {
		_, name, _ := strings.Cut(err.Error(), "choose ")
		writeJSON(w, http.StatusOK, ChoicesResponse{Choices: []string{}, Waiting: name})
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if names == nil {
		names = []string{}
	}
	writeJSON(w, http.StatusOK, ChoicesResponse{Choices: names})
}

// checkDynamicChoices makes sure values of params with choicesFrom are among
// their choices.
func (s *Server) checkDynamicChoices(ctx context.Context, rb *tfv1.Runbook, values map[string]string) error {
	var problems []string
	for _, p := range rb.Spec.Params {
		v := values[p.Name]
		if p.ChoicesFrom == nil || v == "" {
			continue
		}
		names, err := s.choicesOf(ctx, rb, p, values)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", p.Name, err))
		} else if !slices.Contains(names, v) {
			problems = append(problems, fmt.Sprintf("%s: %q is not one of the choices", p.Name, v))
		}
	}
	if len(problems) > 0 {
		return invalidRun{strings.Join(problems, "; ")}
	}
	return nil
}
