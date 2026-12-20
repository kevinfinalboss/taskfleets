package web

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/kevinfinalboss/taskfleets/internal/config"
	"github.com/kevinfinalboss/taskfleets/internal/executor"
)

// AuditConfigMap keeps the latest audit entries, in the namespace taskfleets
// runs in. Its Role, in config/rbac, names only this ConfigMap.
const AuditConfigMap = "taskfleets-audit"

const (
	auditKey = "entries.jsonl"
	// how many entries are kept, and at most how many bytes: a ConfigMap
	// holds 1 MiB
	auditMaxEntries = 3000
	auditMaxBytes   = 800 * 1024
)

// AuditEntry is one thing someone did.
type AuditEntry struct {
	Time    time.Time         `json:"time"`
	User    string            `json:"user,omitempty"`
	Action  string            `json:"action"`
	Target  string            `json:"target,omitempty"`
	Outcome string            `json:"outcome"`
	Details map[string]string `json:"details,omitempty"`
}

// project is the namespace an entry is about, or "" for entries about no
// project, such as logins and tokens.
func (e AuditEntry) project() string {
	ns, _, ok := strings.Cut(e.Target, "/")
	if !ok && strings.HasPrefix(e.Action, "sync") {
		return e.Target
	}
	if !ok {
		return ""
	}
	return ns
}

// AuditLog keeps audit entries in a ConfigMap, newest last. Requests hand
// entries over without waiting; Start writes them in batches.
type AuditLog struct {
	Client    client.Client
	Reader    client.Reader
	Namespace string
	// Every is how often batches are written.
	Every time.Duration

	ch chan AuditEntry
}

// NewAuditLog makes an audit log that keeps entries in namespace.
func NewAuditLog(c client.Client, reader client.Reader, namespace string) *AuditLog {
	return &AuditLog{Client: c, Reader: reader, Namespace: namespace, ch: make(chan AuditEntry, 1000)}
}

// Record queues an entry. When the queue is full it is dropped: the
// controller's own log line, written either way, still has it.
func (a *AuditLog) Record(e AuditEntry) {
	select {
	case a.ch <- e:
	default:
	}
}

// NeedLeaderElection lets every replica write the entries of its requests.
func (a *AuditLog) NeedLeaderElection() bool { return false }

// Start writes queued entries until ctx ends, then the last ones.
func (a *AuditLog) Start(ctx context.Context) error {
	every := a.Every
	if every == 0 {
		every = 2 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	var batch []AuditEntry
	flush := func(ctx context.Context) {
		if len(batch) == 0 {
			return
		}
		if err := a.append(ctx, batch); err != nil {
			logf.FromContext(ctx).Error(err, "saving audit entries", "count", len(batch))
			if len(batch) > 1000 {
				batch = batch[len(batch)-1000:]
			}
			return
		}
		batch = nil
	}
	for {
		select {
		case <-ctx.Done():
			// drain what is queued, with a little time of its own
			for {
				select {
				case e := <-a.ch:
					batch = append(batch, e)
					continue
				default:
				}
				break
			}
			last, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			flush(last)
			cancel()
			return nil
		case e := <-a.ch:
			batch = append(batch, e)
		case <-t.C:
			flush(ctx)
		}
	}
}

// append adds entries to the ConfigMap, again on conflicts.
func (a *AuditLog) append(ctx context.Context, entries []AuditEntry) error {
	var err error
	for range 5 {
		var cm corev1.ConfigMap
		getErr := a.Reader.Get(ctx, client.ObjectKey{Namespace: a.Namespace, Name: AuditConfigMap}, &cm)
		if getErr != nil && !apierrors.IsNotFound(getErr) {
			return getErr
		}
		all := append(parseAudit(cm.Data[auditKey]), entries...)
		data := encodeAudit(all)
		if apierrors.IsNotFound(getErr) {
			cm = corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name: AuditConfigMap, Namespace: a.Namespace,
					Labels: map[string]string{executor.LabelManagedBy: executor.ManagedBy},
				},
				Data: map[string]string{auditKey: data},
			}
			err = a.Client.Create(ctx, &cm)
		} else {
			if cm.Data == nil {
				cm.Data = map[string]string{}
			}
			cm.Data[auditKey] = data
			err = a.Client.Update(ctx, &cm)
		}
		if !apierrors.IsConflict(err) && !apierrors.IsAlreadyExists(err) {
			return err
		}
	}
	return err
}

func parseAudit(s string) []AuditEntry {
	var out []AuditEntry
	scanner := bufio.NewScanner(strings.NewReader(s))
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		var e AuditEntry
		if json.Unmarshal(scanner.Bytes(), &e) == nil {
			out = append(out, e)
		}
	}
	return out
}

// encodeAudit writes the newest entries that fit, one JSON object a line.
func encodeAudit(all []AuditEntry) string {
	if len(all) > auditMaxEntries {
		all = all[len(all)-auditMaxEntries:]
	}
	lines := make([]string, 0, len(all))
	size := 0
	for _, e := range slices.Backward(all) {
		b, err := json.Marshal(e)
		if err != nil {
			continue
		}
		if size+len(b)+1 > auditMaxBytes {
			break
		}
		size += len(b) + 1
		lines = append(lines, string(b))
	}
	slices.Reverse(lines)
	return strings.Join(lines, "\n")
}

// Entries reads the kept entries, oldest first.
func (a *AuditLog) Entries(ctx context.Context) ([]AuditEntry, error) {
	var cm corev1.ConfigMap
	err := a.Reader.Get(ctx, client.ObjectKey{Namespace: a.Namespace, Name: AuditConfigMap}, &cm)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseAudit(cm.Data[auditKey]), nil
}

type auditLogKey struct{}

// withAudit makes the audit log reachable from audit().
func (s *Server) withAudit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Audit != nil {
			r = r.WithContext(context.WithValue(r.Context(), auditLogKey{}, s.Audit))
		}
		next.ServeHTTP(w, r)
	})
}

// keep sends what audit() logs to the audit log too. Denied attempts by
// nobody in particular, such as wrong passwords, stay in the controller's
// log only, so they cannot flood the entries out.
func keep(r *http.Request, action, target, outcome string, kv ...any) {
	a, _ := r.Context().Value(auditLogKey{}).(*AuditLog)
	if a == nil {
		return
	}
	e := AuditEntry{Time: time.Now().UTC().Truncate(time.Second), User: userOf(r).Name, Action: action, Target: target, Outcome: outcome}
	for i := 0; i+1 < len(kv); i += 2 {
		k, _ := kv[i].(string)
		v := fmt.Sprint(kv[i+1])
		if k == "user" && e.User == "" {
			e.User = v
			continue
		}
		if e.Details == nil {
			e.Details = map[string]string{}
		}
		e.Details[k] = v
	}
	if action == "webhook" && e.User == "" {
		_, name, _ := strings.Cut(target, "/")
		e.User = "webhook:" + name
	}
	if e.User == "" && outcome != "ok" {
		return
	}
	if viaToken(r) {
		if e.Details == nil {
			e.Details = map[string]string{}
		}
		e.Details["via"] = "API token"
	}
	a.Record(e)
}

// canAudit says whether the user is an admin anywhere, and so may see some
// of the audit log.
func (s *Server) canAudit(u config.User) bool {
	if u.Role == config.RoleAdmin {
		return true
	}
	if s.Access == nil {
		return false
	}
	for _, g := range s.Access.Grants {
		if g.Role == config.RoleAdmin && g.Folder == "" && (slices.Contains(g.Users, u.Name) ||
			slices.ContainsFunc(g.Groups, func(gr string) bool { return slices.Contains(u.Groups, gr) })) {
			return true
		}
	}
	return false
}

// listAudit shows admins the entries of the projects they administer, and
// global admins everything, newest first.
func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	user := userOf(r)
	if s.Audit == nil {
		writeError(w, http.StatusNotFound, "the audit log is not available here")
		return
	}
	if !s.canAudit(user) {
		writeError(w, http.StatusForbidden, "only admins can read the audit log")
		return
	}
	entries, err := s.Audit.Entries(r.Context())
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	limit := 500
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 && n <= auditMaxEntries {
		limit = n
	}
	project := r.URL.Query().Get("project")
	admin := map[string]bool{}
	out := []AuditEntry{}
	for i := len(entries) - 1; i >= 0 && len(out) < limit; i-- {
		e := entries[i]
		ns := e.project()
		if project != "" && ns != project {
			continue
		}
		if ns == "" {
			if user.Role != config.RoleAdmin {
				continue
			}
		} else {
			ok, seen := admin[ns]
			if !seen {
				ok = s.roleIn(r, ns, "") == config.RoleAdmin
				admin[ns] = ok
			}
			if !ok {
				continue
			}
		}
		out = append(out, e)
	}
	writeJSON(w, http.StatusOK, out)
}
