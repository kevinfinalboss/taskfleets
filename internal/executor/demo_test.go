package executor

import (
	"context"
	"strings"
	"testing"
	"time"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func TestDemoRunGoesThroughThePhases(t *testing.T) {
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	d := NewDemoExecutor()
	d.Now = c.now
	run := sampleRun()
	ctx := context.Background()

	if _, err := d.Start(ctx, run, sampleRunbook(), nil); err != nil {
		t.Fatal(err)
	}
	obs, _ := d.Observe(ctx, run)
	if obs.Phase != tfv1.RunPending {
		t.Fatalf("right after start: %s", obs.Phase)
	}
	c.advance(1500 * time.Millisecond)
	obs, _ = d.Observe(ctx, run)
	if obs.Phase != tfv1.RunRunning {
		t.Fatalf("after the start delay: %s", obs.Phase)
	}
	if len(d.Logs(run)) == 0 {
		t.Error("a running demo run must have logs")
	}
	c.advance(10 * time.Second)
	obs, _ = d.Observe(ctx, run)
	if !obs.Phase.Finished() || obs.ExitCode == nil || obs.CompletionTime == nil {
		t.Fatalf("after its duration the run must finish: %+v", obs)
	}
	logs := d.Logs(run)
	if !strings.Contains(logs[0], "demo mode, nothing is executed") {
		t.Errorf("first log line must say nothing runs: %q", logs[0])
	}
	if last := logs[len(logs)-1]; last != "done" && !strings.HasPrefix(last, "error:") {
		t.Errorf("last line must close the run, got %q", last)
	}
}

func TestDemoOutcomeIsStableForARun(t *testing.T) {
	a, b := NewDemoExecutor(), NewDemoExecutor()
	ctx := context.Background()
	start := time.Unix(1_700_000_000, 0)
	a.Now = func() time.Time { return start }
	b.Now = a.Now
	_, _ = a.Start(ctx, sampleRun(), sampleRunbook(), nil)
	_, _ = b.Start(ctx, sampleRun(), sampleRunbook(), nil)
	later := func() time.Time { return start.Add(time.Minute) }
	a.Now, b.Now = later, later
	oa, _ := a.Observe(ctx, sampleRun())
	ob, _ := b.Observe(ctx, sampleRun())
	if oa.Phase != ob.Phase {
		t.Errorf("same run, different outcomes: %s vs %s", oa.Phase, ob.Phase)
	}
}

func TestDemoForgetsOldRuns(t *testing.T) {
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	d := NewDemoExecutor()
	d.Now = c.now
	_, _ = d.Start(context.Background(), sampleRun(), sampleRunbook(), nil)
	c.advance(2 * time.Hour)
	d.Forget(time.Hour)
	obs, _ := d.Observe(context.Background(), sampleRun())
	if obs.Phase != tfv1.RunFailed {
		t.Errorf("a forgotten run must report it was lost, got %s", obs.Phase)
	}
}
