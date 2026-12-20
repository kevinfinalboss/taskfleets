package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
)

func TestVictoriaLogsQuery(t *testing.T) {
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		v, _ := url.ParseQuery(string(body))
		query = v.Get("query")
		_, _ = io.WriteString(w, `{"_msg":"first"}`+"\n"+`{"_msg":"the token is ****"}`+"\n")
	}))
	defer srv.Close()
	from := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	lines, err := (&VictoriaLogs{URL: srv.URL + "/"}).Lines(context.Background(), "ops", "r-pod", from, from.Add(time.Hour))
	if err != nil || !slices.Equal(lines, []string{"first", "the token is ****"}) {
		t.Fatalf("lines=%q err=%v", lines, err)
	}
	for _, want := range []string{
		`_time:[2026-12-20T10:00:00Z, 2026-12-20T11:00:00Z]`,
		`kubernetes.pod_namespace="ops",kubernetes.pod_name="r-pod",kubernetes.container_name="run"`,
		`sort by (_time)`,
	} {
		if !strings.Contains(query, want) {
			t.Errorf("%q not in %s", want, query)
		}
	}
}

type fakeArchive struct {
	lines    []string
	from, to time.Time
}

func (f *fakeArchive) Lines(_ context.Context, _, _ string, from, to time.Time) ([]string, error) {
	f.from, f.to = from, to
	return f.lines, nil
}

func TestGonePodsAreReadFromTheArchive(t *testing.T) {
	start := metav1.NewTime(time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC))
	end := metav1.NewTime(start.Add(time.Minute))
	run := &tfv1.Run{
		ObjectMeta: metav1.ObjectMeta{Name: "r", Namespace: "ops"},
		Status: tfv1.RunStatus{Phase: tfv1.RunSucceeded, CompletionTime: &end, Steps: []tfv1.StepStatus{
			{Name: "main", Phase: tfv1.StepSucceeded, PodName: "r-pod", StartTime: &start, CompletionTime: &end},
		}},
	}
	archive := &fakeArchive{lines: []string{"hello"}}
	p := &PodLogs{Archive: archive}
	var got []string
	if err := p.archived(context.Background(), run, "main", "r-pod", func(l string) { got = append(got, l) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1] != "hello" {
		t.Errorf("lines = %q", got)
	}
	if !archive.from.Equal(start.Add(-5*time.Minute)) || !archive.to.Equal(end.Add(10*time.Minute)) {
		t.Errorf("window %v..%v", archive.from, archive.to)
	}

	archive.lines = nil
	if err := p.archived(context.Background(), run, "main", "r-pod", func(string) {}); err != ErrLogsGone {
		t.Errorf("empty archive: %v", err)
	}
	if err := (&PodLogs{}).archived(context.Background(), run, "main", "r-pod", func(string) {}); err != ErrLogsGone {
		t.Errorf("no archive: %v", err)
	}
}
