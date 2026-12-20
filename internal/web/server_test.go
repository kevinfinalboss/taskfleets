package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/config"
	"github.com/kevinfinalboss/taskfleets/internal/executor"
)

type fakeLogs struct {
	lines []string
	err   error
}

func (f *fakeLogs) Stream(_ context.Context, _ client.ObjectKey, _ string, emit func(string)) error {
	for _, l := range f.lines {
		emit(l)
	}
	return f.err
}

type harness struct {
	t      *testing.T
	srv    *httptest.Server
	server *Server
	c      client.Client
	jar    []*http.Cookie
}

func newHarness(t *testing.T, demo bool, objs ...client.Object) *harness {
	t.Helper()
	return newHarnessWithAccess(t, demo, nil, objs...)
}

func newHarnessWithAccess(t *testing.T, demo bool, access *config.Config, objs ...client.Object) *harness {
	t.Helper()
	s := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(s)
	_ = tfv1.AddToScheme(s)
	// the fake client applies even on a dry run; the API server does not
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).WithStatusSubresource(&tfv1.Webhook{}).WithInterceptorFuncs(interceptor.Funcs{
		Apply: func(ctx context.Context, c client.WithWatch, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
			if o := (&client.ApplyOptions{}).ApplyOptions(opts); len(o.DryRun) > 0 {
				return nil
			}
			return c.Apply(ctx, obj, opts...)
		},
	}).Build()
	auth, err := NewAuth(testUsers, "admin", "s3cret", []byte("test-key"), demo)
	if err != nil {
		t.Fatal(err)
	}
	ui := fstest.MapFS{
		"index.html":      {Data: []byte("<html>app</html>")},
		"assets/app-1.js": {Data: []byte("console.log(1)")},
		"favicon.svg":     {Data: []byte("<svg/>")},
	}
	server := &Server{Client: c, Auth: auth, Access: access, Logs: &fakeLogs{lines: []string{"hello", "world"}}, UI: ui,
		Reader: c, TokenNamespace: "taskfleets"}
	h := &harness{t: t, c: c, server: server, srv: httptest.NewServer(server.Handler())}
	t.Cleanup(h.srv.Close)
	return h
}

func (h *harness) do(method, path, body string, headers ...string) (*http.Response, string) {
	h.t.Helper()
	req, _ := http.NewRequest(method, h.srv.URL+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	for _, c := range h.jar {
		req.AddCookie(c)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	h.jar = append(h.jar, res.Cookies()...)
	return res, string(b)
}

func (h *harness) login() { h.loginAs("admin", "s3cret") }

func (h *harness) loginAs(user, password string) {
	h.t.Helper()
	h.jar = nil
	b, _ := json.Marshal(loginRequest{Username: user, Password: password})
	res, body := h.do("POST", "/api/login", string(b))
	if res.StatusCode != 200 {
		h.t.Fatalf("login as %s: %d %s", user, res.StatusCode, body)
	}
}

func runbook() *tfv1.Runbook {
	return &tfv1.Runbook{
		ObjectMeta: metav1.ObjectMeta{Name: "hello", Namespace: "ops"},
		Spec: tfv1.RunbookSpec{
			Description: "says hello",
			Tags:        []string{"example"},
			Script:      new("echo hi"),
			Params:      []tfv1.Param{{Name: "who", Required: true}},
		},
	}
}

func TestAPIRequiresLogin(t *testing.T) {
	h := newHarness(t, false, runbook())
	for _, path := range []string{"/api/me", "/api/runbooks", "/api/runs"} {
		if res, _ := h.do("GET", path, ""); res.StatusCode != 401 {
			t.Errorf("%s: got %d, want 401", path, res.StatusCode)
		}
	}
}

func TestLoginWithWrongPasswordFails(t *testing.T) {
	h := newHarness(t, false)
	res, body := h.do("POST", "/api/login", `{"username":"admin","password":"nope"}`)
	if res.StatusCode != 401 || !strings.Contains(body, "wrong username or password") {
		t.Fatalf("got %d %s", res.StatusCode, body)
	}
}

func TestLoginThenUseTheAPI(t *testing.T) {
	h := newHarness(t, false, runbook())
	h.login()
	res, body := h.do("GET", "/api/me", "")
	if res.StatusCode != 200 || !strings.Contains(body, `"user":"admin"`) {
		t.Fatalf("me: %d %s", res.StatusCode, body)
	}
	var list []RunbookSummary
	_, body = h.do("GET", "/api/runbooks", "")
	_ = json.Unmarshal([]byte(body), &list)
	if len(list) != 1 || list[0].Name != "hello" || list[0].ParamCount != 1 {
		t.Fatalf("runbooks: %s", body)
	}
}

func TestSessionCookieIsHardened(t *testing.T) {
	h := newHarness(t, false)
	res, _ := h.do("POST", "/api/login", `{"username":"admin","password":"s3cret"}`)
	c := res.Cookies()[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Errorf("cookie must be HttpOnly and SameSite=Strict: %+v", c)
	}
}

func TestTamperedCookieIsRejected(t *testing.T) {
	h := newHarness(t, false)
	h.login()
	h.jar[0].Value = strings.Replace(h.jar[0].Value, ".", "x.", 1)
	if res, _ := h.do("GET", "/api/me", ""); res.StatusCode != 401 {
		t.Errorf("tampered cookie accepted: %d", res.StatusCode)
	}
}

func TestExpiredSessionIsRejected(t *testing.T) {
	auth, _ := NewAuth(nil, "admin", "pw", []byte("k"), false)
	rec := httptest.NewRecorder()
	auth.Issue(rec, httptest.NewRequest("GET", "/", nil), "admin")
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(rec.Result().Cookies()[0])
	if u, _ := auth.User(req); u.Name != "admin" {
		t.Fatal("fresh session must be valid")
	}
	auth.now = func() time.Time { return time.Now().Add(13 * time.Hour) }
	if _, ok := auth.User(req); ok {
		t.Error("session older than 12h must be rejected")
	}
}

func TestNoPasswordWithoutDemoRefusesToStart(t *testing.T) {
	if _, err := NewAuth(nil, "admin", "", nil, false); err == nil {
		t.Error("the UI must not start without a password")
	}
}

func TestStartRunValidatesParamsFirst(t *testing.T) {
	h := newHarness(t, false, runbook())
	h.login()
	res, body := h.do("POST", "/api/runbooks/ops/hello/runs", `{"params":{}}`)
	if res.StatusCode != 422 || !strings.Contains(body, "who is required") {
		t.Fatalf("got %d %s", res.StatusCode, body)
	}
	var runs tfv1.RunList
	_ = h.c.List(context.Background(), &runs)
	if len(runs.Items) != 0 {
		t.Error("an invalid request must not create a run")
	}
}

func TestStartRunRecordsWhoAsked(t *testing.T) {
	h := newHarness(t, false, runbook())
	h.login()
	res, body := h.do("POST", "/api/runbooks/ops/hello/runs", `{"params":{"who":"Kevin"}}`)
	if res.StatusCode != 201 {
		t.Fatalf("got %d %s", res.StatusCode, body)
	}
	var runs tfv1.RunList
	_ = h.c.List(context.Background(), &runs)
	if len(runs.Items) != 1 {
		t.Fatalf("got %d runs", len(runs.Items))
	}
	r := runs.Items[0]
	if r.Spec.RequestedBy != "admin" || r.Spec.Params["who"] != "Kevin" || r.Labels[executor.LabelRunbook] != "hello" {
		t.Errorf("run = %+v", r)
	}
}

func TestStartRunOnMissingRunbook(t *testing.T) {
	h := newHarness(t, false)
	h.login()
	if res, _ := h.do("POST", "/api/runbooks/ops/nope/runs", `{"params":{}}`); res.StatusCode != 404 {
		t.Errorf("got %d, want 404", res.StatusCode)
	}
}

func TestRerunKeepsTheParams(t *testing.T) {
	old := &tfv1.Run{
		ObjectMeta: metav1.ObjectMeta{Name: "hello-1", Namespace: "ops"},
		Spec:       tfv1.RunSpec{RunbookRef: "hello", Params: map[string]string{"who": "Ana"}},
	}
	h := newHarness(t, false, runbook(), old)
	h.login()
	if res, body := h.do("POST", "/api/runs/ops/hello-1/rerun", "{}"); res.StatusCode != 201 {
		t.Fatalf("got %d %s", res.StatusCode, body)
	}
	var runs tfv1.RunList
	_ = h.c.List(context.Background(), &runs)
	if len(runs.Items) != 2 {
		t.Fatalf("got %d runs", len(runs.Items))
	}
	for _, r := range runs.Items {
		if r.Spec.Params["who"] != "Ana" {
			t.Errorf("rerun lost params: %+v", r.Spec)
		}
	}
}

func TestListRunsFiltersByPhase(t *testing.T) {
	ok := &tfv1.Run{
		ObjectMeta: metav1.ObjectMeta{Name: "a", Namespace: "ops", Labels: map[string]string{executor.LabelRunbook: "hello"}},
		Spec:       tfv1.RunSpec{RunbookRef: "hello"}, Status: tfv1.RunStatus{Phase: tfv1.RunSucceeded},
	}
	bad := ok.DeepCopy()
	bad.Name = "b"
	bad.Status.Phase = tfv1.RunFailed
	h := newHarness(t, false, runbook(), ok, bad)
	h.login()
	_, body := h.do("GET", "/api/runs?phase=Failed", "")
	if !strings.Contains(body, `"name":"b"`) || strings.Contains(body, `"name":"a"`) {
		t.Errorf("phase filter: %s", body)
	}
}

func TestLogsStreamAsServerSentEvents(t *testing.T) {
	run := &tfv1.Run{
		ObjectMeta: metav1.ObjectMeta{Name: "hello-1", Namespace: "ops"},
		Spec:       tfv1.RunSpec{RunbookRef: "hello"},
	}
	h := newHarness(t, false, runbook(), run)
	h.login()
	if res, _ := h.do("GET", "/api/runs/ops/missing/logs", ""); res.StatusCode != 404 {
		t.Errorf("logs of a missing run = %d, want 404", res.StatusCode)
	}
	res, body := h.do("GET", "/api/runs/ops/hello-1/logs", "")
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type = %q", ct)
	}
	want := "event: line\ndata: \"hello\"\n\nevent: line\ndata: \"world\"\n\nevent: end\n"
	if !strings.HasPrefix(body, want) {
		t.Errorf("stream = %q", body)
	}
}

func TestCrossSitePostIsRefused(t *testing.T) {
	h := newHarness(t, false, runbook())
	h.login()
	res, _ := h.do("POST", "/api/runbooks/ops/hello/runs", `{"params":{"who":"x"}}`, "Sec-Fetch-Site", "cross-site")
	if res.StatusCode != 403 {
		t.Errorf("got %d, want 403", res.StatusCode)
	}
}

func TestNonJSONBodyIsRefused(t *testing.T) {
	h := newHarness(t, false, runbook())
	h.login()
	req, _ := http.NewRequest("POST", h.srv.URL+"/api/login", strings.NewReader("username=admin"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, _ := http.DefaultClient.Do(req)
	if res.StatusCode != 415 {
		t.Errorf("got %d, want 415", res.StatusCode)
	}
}

func TestDemoNeedsNoLogin(t *testing.T) {
	h := newHarness(t, true, runbook())
	res, body := h.do("GET", "/api/me", "")
	if res.StatusCode != 200 || !strings.Contains(body, `"demo":true`) {
		t.Fatalf("got %d %s", res.StatusCode, body)
	}
}

func TestUIServesFilesAndFallsBackToIndex(t *testing.T) {
	h := newHarness(t, false)
	res, body := h.do("GET", "/runs/ops/hello-1", "")
	if res.StatusCode != 200 || body != "<html>app</html>" {
		t.Errorf("app route: %d %q", res.StatusCode, body)
	}
	res, _ = h.do("GET", "/assets/app-1.js", "")
	if !strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Error("hashed assets must be cached for good")
	}
	if res.Header.Get("Content-Security-Policy") == "" {
		t.Error("responses must carry a CSP")
	}
	if res, _ := h.do("GET", "/api/nope", ""); res.StatusCode != 404 {
		t.Errorf("unknown API path: %d", res.StatusCode)
	}
}
