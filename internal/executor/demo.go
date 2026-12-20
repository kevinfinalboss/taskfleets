package executor

import (
	"context"
	"fmt"
	"hash/fnv"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
)

// DemoExecutor simulates runs without creating anything in the cluster. Each
// run goes through the same phases as a real one and writes believable log
// lines, so a public demo can never execute code.
type DemoExecutor struct {
	// Now is the clock; tests replace it.
	Now func() time.Time

	mu   sync.Mutex
	runs map[string]*demoRun
}

type demoRun struct {
	started  time.Time
	duration time.Duration
	fails    bool
	lines    []string
}

// NewDemoExecutor returns a demo executor using the real clock.
func NewDemoExecutor() *DemoExecutor {
	return &DemoExecutor{Now: time.Now, runs: map[string]*demoRun{}}
}

const demoStartDelay = time.Second

// Start records the run. Duration and outcome come from the run's name, so
// they stay the same if the controller restarts mid-run.
func (d *DemoExecutor) Start(_ context.Context, run *tfv1.Run, step Step) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	key := run.Namespace + "/" + step.JobName
	if _, ok := d.runs[key]; !ok {
		h := fnv.New32a()
		_, _ = h.Write([]byte(step.JobName))
		seed := h.Sum32()
		d.runs[key] = &demoRun{
			started:  d.Now(),
			duration: time.Duration(3+seed%6) * time.Second,
			fails:    seed%5 == 0,
			lines:    demoLines(step),
		}
	}
	return nil
}

// Observe moves the simulated run forward with the clock.
func (d *DemoExecutor) Observe(_ context.Context, run *tfv1.Run, jobName string) (Observation, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	r, ok := d.runs[run.Namespace+"/"+jobName]
	if !ok {
		return Observation{
			Phase:   tfv1.RunFailed,
			Reason:  tfv1.ReasonPodFailed,
			Message: "the demo restarted and lost this run",
		}, nil
	}
	elapsed := d.Now().Sub(r.started)
	pod := "demo-" + jobName
	switch {
	case elapsed < demoStartDelay:
		return Observation{Phase: tfv1.RunPending, Message: "waiting for the pod to start"}, nil
	case elapsed < demoStartDelay+r.duration:
		return Observation{
			Phase:     tfv1.RunRunning,
			Message:   "running",
			PodName:   pod,
			StartTime: &metav1.Time{Time: r.started.Add(demoStartDelay)},
		}, nil
	}
	obs := Observation{
		PodName:        pod,
		StartTime:      &metav1.Time{Time: r.started.Add(demoStartDelay)},
		CompletionTime: &metav1.Time{Time: r.started.Add(demoStartDelay + r.duration)},
	}
	if r.fails {
		obs.Phase = tfv1.RunFailed
		obs.Reason = tfv1.ReasonExitCode
		obs.ExitCode = new(int32(1))
		obs.Message = "exited with code 1"
		obs.Attempts = 1
	} else {
		obs.Attempts = 1
		obs.Phase = tfv1.RunSucceeded
		obs.ExitCode = new(int32(0))
		obs.Message = "finished successfully"
	}
	return obs, nil
}

// Logs returns the log lines the run has written so far.
func (d *DemoExecutor) Logs(run *tfv1.Run, jobName string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	r, ok := d.runs[run.Namespace+"/"+jobName]
	if !ok {
		return nil
	}
	elapsed := d.Now().Sub(r.started) - demoStartDelay
	if elapsed <= 0 {
		return nil
	}
	total := len(r.lines)
	shown := min(total, int(float64(total)*elapsed.Seconds()/r.duration.Seconds())+1)
	out := append([]string(nil), r.lines[:shown]...)
	if shown == total && elapsed >= r.duration {
		if r.fails {
			out = append(out, "error: step failed, exiting with code 1")
		} else {
			out = append(out, "done")
		}
	}
	return out
}

// Cancel drops the simulated step.
func (d *DemoExecutor) Cancel(_ context.Context, run *tfv1.Run, jobName string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.runs, run.Namespace+"/"+jobName)
	return nil
}

// Forget drops runs older than the given age, so a long-running demo does not
// keep them in memory forever.
func (d *DemoExecutor) Forget(olderThan time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for key, r := range d.runs {
		if d.Now().Sub(r.started) > olderThan {
			delete(d.runs, key)
		}
	}
}

func demoLines(step Step) []string {
	lines := []string{fmt.Sprintf("starting runbook %s, step %s (demo mode, nothing is executed)", step.Runbook, step.Name)}
	for _, e := range step.Env {
		if e.ValueFrom != nil {
			lines = append(lines, fmt.Sprintf("param %s=%s", e.Name, "****"))
			continue
		}
		lines = append(lines, fmt.Sprintf("param %s=%s", e.Name, e.Value))
	}
	return append(lines,
		"checking cluster access",
		"reading current state",
		"applying changes",
		"waiting for rollout",
		"verifying",
	)
}
