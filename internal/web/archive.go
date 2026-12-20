package web

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kevinfinalboss/taskfleets/internal/executor"
)

// LogArchive keeps the logs of pods that no longer exist.
type LogArchive interface {
	// Lines returns the lines a pod's run container wrote between from and
	// to, oldest first. None, with no error, when the archive has nothing.
	Lines(ctx context.Context, namespace, pod string, from, to time.Time) ([]string, error)
}

// maxArchivedLines matches what the UI keeps of a log.
const maxArchivedLines = 10_000

// VictoriaLogs reads pod logs a collector shipped to VictoriaLogs, as the
// victoria-logs-collector does, with the kubernetes.* fields.
type VictoriaLogs struct {
	URL    string
	Client *http.Client
}

func quote(s string) string {
	return strconv.Quote(s)
}

// Lines runs a LogsQL query for the pod's container.
func (v *VictoriaLogs) Lines(ctx context.Context, namespace, pod string, from, to time.Time) ([]string, error) {
	q := fmt.Sprintf(`_time:[%s, %s] _stream:{kubernetes.pod_namespace=%s,kubernetes.pod_name=%s,kubernetes.container_name=%s} | sort by (_time) limit %d | fields _msg`,
		from.UTC().Format(time.RFC3339), to.UTC().Format(time.RFC3339),
		quote(namespace), quote(pod), quote(executor.ContainerName), maxArchivedLines)
	form := url.Values{"query": {q}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(v.URL, "/")+"/select/logsql/query",
		strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c := v.Client
	if c == nil {
		c = &http.Client{Timeout: 20 * time.Second}
	}
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the log archive answered %s", res.Status)
	}
	var lines []string
	scanner := bufio.NewScanner(res.Body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		var entry struct {
			Msg string `json:"_msg"`
		}
		if json.Unmarshal(scanner.Bytes(), &entry) == nil {
			lines = append(lines, entry.Msg)
		}
	}
	return lines, scanner.Err()
}
