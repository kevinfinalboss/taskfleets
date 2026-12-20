package notify

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/config"
)

type sink struct {
	mu     sync.Mutex
	bodies []string
	fail   int
}

func (s *sink) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.fail > 0 {
			s.fail--
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		b, _ := io.ReadAll(r.Body)
		s.bodies = append(s.bodies, string(b))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func failedRun() (*tfv1.Runbook, *tfv1.Run) {
	rb := &tfv1.Runbook{
		ObjectMeta: metav1.ObjectMeta{Name: "deploy", Namespace: "ops"},
		Spec: tfv1.RunbookSpec{Notify: []tfv1.Notification{
			{Channel: "ops", On: []tfv1.NotifyEvent{tfv1.NotifyFailed}},
			{Channel: "missing", On: []tfv1.NotifyEvent{tfv1.NotifyFailed}},
		}},
	}
	run := &tfv1.Run{
		ObjectMeta: metav1.ObjectMeta{Name: "deploy-1", Namespace: "ops"},
		Spec:       tfv1.RunSpec{RunbookRef: "deploy", RequestedBy: "@everyone"},
		Status:     tfv1.RunStatus{Phase: tfv1.RunFailed, Reason: "ExitCode", Message: "exited with code 1"},
	}
	return rb, run
}

func TestDiscordMessageWithoutMentions(t *testing.T) {
	s := &sink{}
	srv := s.server(t)
	n := &Notifier{
		Channels:    map[string]config.Channel{"ops": {Type: config.ChannelDiscord, URL: srv.URL}},
		ExternalURL: "https://tf.example.com/",
		Log:         logr.Discard(),
	}
	rb, run := failedRun()
	n.Notify(rb, run)
	n.Wait()
	if len(s.bodies) != 1 {
		t.Fatalf("got %d messages", len(s.bodies))
	}
	var msg map[string]any
	_ = json.Unmarshal([]byte(s.bodies[0]), &msg)
	if mentions := msg["allowed_mentions"].(map[string]any)["parse"].([]any); len(mentions) != 0 {
		t.Errorf("mentions must be off: %v", mentions)
	}
	embed := msg["embeds"].([]any)[0].(map[string]any)
	if embed["title"] != "deploy-1 failed" || embed["url"] != "https://tf.example.com/runs/ops/deploy-1" {
		t.Errorf("embed = %v", embed)
	}
}

func TestOnlyChosenEventsAreSent(t *testing.T) {
	s := &sink{}
	srv := s.server(t)
	n := &Notifier{Channels: map[string]config.Channel{"ops": {Type: config.ChannelWebhook, URL: srv.URL}}, Log: logr.Discard()}
	rb, run := failedRun()
	run.Status.Phase = tfv1.RunSucceeded
	n.Notify(rb, run)
	run.Status.Phase = tfv1.RunRunning
	n.Notify(rb, run)
	n.Wait()
	if len(s.bodies) != 0 {
		t.Errorf("sent %v", s.bodies)
	}
}

func TestRetriesThenDelivers(t *testing.T) {
	s := &sink{fail: 2}
	srv := s.server(t)
	n := &Notifier{
		Channels: map[string]config.Channel{"ops": {Type: config.ChannelSlack, URL: srv.URL}},
		Log:      logr.Discard(),
		Backoff:  []time.Duration{time.Millisecond, time.Millisecond},
	}
	rb, run := failedRun()
	run.Status.Message = "<script> & co"
	n.Notify(rb, run)
	n.Wait()
	if len(s.bodies) != 1 {
		t.Fatalf("got %d messages", len(s.bodies))
	}
	if !strings.Contains(s.bodies[0], `\u0026lt;script\u0026gt; \u0026amp; co`) {
		t.Errorf("slack text must be escaped: %s", s.bodies[0])
	}
}

func TestEventFor(t *testing.T) {
	for phase, want := range map[tfv1.RunPhase]bool{
		tfv1.RunAwaitingApproval: true, tfv1.RunSucceeded: true, tfv1.RunFailed: true,
		tfv1.RunPending: false, tfv1.RunRunning: false,
	} {
		if _, ok := EventFor(&tfv1.Run{Status: tfv1.RunStatus{Phase: phase}}); ok != want {
			t.Errorf("%s: %v", phase, ok)
		}
	}
}
