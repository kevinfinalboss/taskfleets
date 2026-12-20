// Package notify tells people about runs through Discord, Slack or webhooks.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/config"
)

// Event is what a message is about.
type Event struct {
	Kind        tfv1.NotifyEvent `json:"event"`
	Namespace   string           `json:"namespace"`
	Run         string           `json:"run"`
	Runbook     string           `json:"runbook"`
	RequestedBy string           `json:"requestedBy,omitempty"`
	Reason      string           `json:"reason,omitempty"`
	Message     string           `json:"message,omitempty"`
	URL         string           `json:"url,omitempty"`
	At          time.Time        `json:"at"`
}

// EventFor returns the event a run's phase stands for, if any.
func EventFor(run *tfv1.Run) (tfv1.NotifyEvent, bool) {
	switch run.Status.Phase {
	case tfv1.RunAwaitingApproval:
		return tfv1.NotifyAwaitingApproval, true
	case tfv1.RunSucceeded:
		return tfv1.NotifySucceeded, true
	case tfv1.RunFailed:
		return tfv1.NotifyFailed, true
	default:
		return "", false
	}
}

// Notifier sends events to the channels runbooks ask for.
type Notifier struct {
	Channels    map[string]config.Channel
	ExternalURL string
	HTTP        *http.Client
	Log         logr.Logger
	// Backoff is the wait before each retry.
	Backoff []time.Duration

	wg sync.WaitGroup
}

// Notify sends the run's current phase to every channel of the runbook that
// wants it. It returns at once; sending happens in the background.
func (n *Notifier) Notify(runbook *tfv1.Runbook, run *tfv1.Run) {
	kind, ok := EventFor(run)
	if !ok {
		return
	}
	ev := Event{
		Kind:        kind,
		Namespace:   run.Namespace,
		Run:         run.Name,
		Runbook:     runbook.Name,
		RequestedBy: run.Spec.RequestedBy,
		Reason:      run.Status.Reason,
		Message:     run.Status.Message,
		At:          time.Now().UTC(),
	}
	if n.ExternalURL != "" {
		ev.URL = strings.TrimSuffix(n.ExternalURL, "/") + "/runs/" + url.PathEscape(run.Namespace) + "/" + url.PathEscape(run.Name)
	}
	for _, rule := range runbook.Spec.Notify {
		if !slices.Contains(rule.On, kind) {
			continue
		}
		ch, ok := n.Channels[rule.Channel]
		if !ok {
			n.Log.Info("runbook names an unknown notification channel", "runbook", runbook.Name, "channel", rule.Channel)
			continue
		}
		n.wg.Go(func() { n.send(rule.Channel, ch, ev) })
	}
}

// Wait blocks until every message in flight is sent or given up.
func (n *Notifier) Wait() { n.wg.Wait() }

func (n *Notifier) send(name string, ch config.Channel, ev Event) {
	body, err := Payload(ch.Type, ev)
	if err != nil {
		n.Log.Error(err, "building notification", "channel", name)
		return
	}
	client := n.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	backoff := n.Backoff
	if backoff == nil {
		backoff = []time.Duration{time.Second, 5 * time.Second}
	}
	for attempt := 0; ; attempt++ {
		err = post(client, ch.URL, body)
		if err == nil {
			return
		}
		if attempt >= len(backoff) {
			break
		}
		time.Sleep(backoff[attempt])
	}
	// the URL holds a token: never log it
	n.Log.Error(err, "notification not delivered", "channel", name, "run", ev.Run, "event", ev.Kind)
}

func post(client *http.Client, target string, body []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("invalid channel URL")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "taskfleets")
	res, err := client.Do(req)
	if err != nil {
		// errors from net/http include the URL; keep only the cause
		if uerr, ok := errors.AsType[*url.Error](err); ok {
			return fmt.Errorf("sending failed: %w", uerr.Err)
		}
		return fmt.Errorf("sending failed")
	}
	_ = res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("the channel answered %s", res.Status)
	}
	return nil
}

var titles = map[tfv1.NotifyEvent]string{
	tfv1.NotifyAwaitingApproval: "needs approval",
	tfv1.NotifySucceeded:        "succeeded",
	tfv1.NotifyFailed:           "failed",
}

// Payload renders an event for a channel type.
func Payload(t config.ChannelType, ev Event) ([]byte, error) {
	title := fmt.Sprintf("%s %s", ev.Run, titles[ev.Kind])
	switch t {
	case config.ChannelDiscord:
		color := map[tfv1.NotifyEvent]int{
			tfv1.NotifyAwaitingApproval: 0xE0A526,
			tfv1.NotifySucceeded:        0x22A06B,
			tfv1.NotifyFailed:           0xE0475A,
		}[ev.Kind]
		fields := []map[string]any{
			{"name": "Runbook", "value": ev.Runbook, "inline": true},
			{"name": "Started by", "value": orDash(ev.RequestedBy), "inline": true},
		}
		return json.Marshal(map[string]any{
			"username": "taskfleets",
			// a parameter like "@everyone" must not ping anyone
			"allowed_mentions": map[string]any{"parse": []string{}},
			"embeds": []map[string]any{{
				"title":       title,
				"url":         ev.URL,
				"description": truncate(ev.Message, 2000),
				"color":       color,
				"fields":      fields,
				"timestamp":   ev.At.Format(time.RFC3339),
			}},
		})
	case config.ChannelSlack:
		head := slackEscape(title)
		if ev.URL != "" {
			head = fmt.Sprintf("<%s|%s>", ev.URL, slackEscape(title))
		}
		text := fmt.Sprintf("*%s*\nRunbook %s, started by %s", head, slackEscape(ev.Runbook), slackEscape(orDash(ev.RequestedBy)))
		if ev.Message != "" {
			text += "\n" + slackEscape(truncate(ev.Message, 2000))
		}
		return json.Marshal(map[string]any{"text": text})
	default:
		return json.Marshal(ev)
	}
}

func slackEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
