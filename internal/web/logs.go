package web

import (
	"bufio"
	"context"
	"errors"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/executor"
)

// ErrLogsGone means the run's pod, and with it the logs, no longer exists.
var ErrLogsGone = errors.New("the logs of this run are no longer available")

// LogSource streams the log lines of a run until it ends or ctx is done.
// With a step name it streams that step only; without one it streams every
// step in order, with a header line before each when there are several.
type LogSource interface {
	Stream(ctx context.Context, run client.ObjectKey, step string, emit func(line string)) error
}

// ErrNoStep means the run has no step of that name.
var ErrNoStep = errors.New("this run has no such step")

// followOne streams one step's logs from target, a pod or a demo job, until
// that target ends.
type followOne func(ctx context.Context, run *tfv1.Run, step, target string, emit func(string)) error

// viewSteps is the run's steps; runs from before steps existed have one.
func viewSteps(run *tfv1.Run) []tfv1.StepStatus {
	if len(run.Status.Steps) > 0 {
		return run.Status.Steps
	}
	if run.Status.JobName == "" && run.Status.PodName == "" {
		return nil
	}
	phase := tfv1.StepRunning
	if run.Status.Phase.Finished() {
		phase = tfv1.StepSucceeded
	}
	return []tfv1.StepStatus{{Name: "main", Phase: phase, JobName: run.Status.JobName, PodName: run.Status.PodName}}
}

// follow walks the run's steps and streams each one's target in turn.
// target picks what to read in a step: its pod, or its job in demo mode.
func follow(ctx context.Context, c client.Client, key client.ObjectKey, only string, wait time.Duration,
	target func(tfv1.StepStatus) string, one followOne, emit func(string)) error {
	idx := 0
	followed := ""
	for {
		var run tfv1.Run
		if err := c.Get(ctx, key, &run); err != nil {
			return err
		}
		all := viewSteps(&run)
		steps := all
		if only != "" {
			steps = nil
			for _, st := range all {
				if st.Name == only {
					steps = append(steps, st)
				}
			}
			if len(steps) == 0 && (len(all) > 0 || run.Status.Phase.Finished()) {
				return ErrNoStep
			}
		}
		headers := only == "" && len(all) > 1
		if idx >= len(steps) {
			// one step's logs end with that step; all of them, with the run
			if only != "" || run.Status.Phase.Finished() {
				return nil
			}
			if err := sleep(ctx, wait); err != nil {
				return err
			}
			continue
		}
		st := steps[idx]
		to := target(st)
		switch {
		case st.Phase == tfv1.StepSkipped:
			if headers {
				emit("── step " + st.Name + ": " + st.Message + " ──")
			}
			idx, followed = idx+1, ""
			continue
		case st.RunName != "":
			if !st.Phase.Finished() && !run.Status.Phase.Finished() {
				if err := sleep(ctx, wait); err != nil {
					return err
				}
				continue
			}
			emit("── step " + st.Name + " ran as run " + st.RunName + "; its logs are on that run ──")
			idx, followed = idx+1, ""
			continue
		case to != "" && to != followed:
			switch {
			case followed != "":
				// the step failed and runs again in a new pod
				emit("── step " + st.Name + ", next attempt ──")
			case headers:
				emit("── step " + st.Name + " ──")
			}
			followed = to
			err := one(ctx, &run, st.Name, to, emit)
			if errors.Is(err, ErrLogsGone) && headers {
				emit("(" + err.Error() + ")")
				err = nil
			}
			if err != nil {
				return err
			}
			// the pod ended: the step may now finish, or retry in a new pod
			continue
		case st.Phase.Finished() || run.Status.Phase.Finished():
			// done, or ended before a pod existed, e.g. invalid params
			idx, followed = idx+1, ""
			continue
		}
		if err := sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// PodLogs follows the logs of the run's pods.
type PodLogs struct {
	Client    client.Client
	Clientset kubernetes.Interface
	// Wait is how often to check for a pod that has not started yet.
	Wait time.Duration
	// Archive has the logs of pods that are gone. Optional.
	Archive LogArchive
}

// archived reads a gone pod's logs from the archive, or says they are gone.
func (p *PodLogs) archived(ctx context.Context, run *tfv1.Run, step, pod string, emit func(string)) error {
	if p.Archive == nil {
		return ErrLogsGone
	}
	from, to := run.CreationTimestamp.Time, time.Now()
	for _, st := range viewSteps(run) {
		if st.Name != step {
			continue
		}
		if st.StartTime != nil {
			from = st.StartTime.Time
		}
		if st.CompletionTime != nil {
			to = st.CompletionTime.Time
		}
	}
	if run.Status.CompletionTime != nil && to.After(run.Status.CompletionTime.Time) {
		to = run.Status.CompletionTime.Time
	}
	// clocks and shipping lag a little
	lines, err := p.Archive.Lines(ctx, run.Namespace, pod, from.Add(-5*time.Minute), to.Add(10*time.Minute))
	if err != nil {
		logf.FromContext(ctx).Error(err, "reading archived logs", "run", run.Name, "pod", pod)
		return ErrLogsGone
	}
	if len(lines) == 0 {
		return ErrLogsGone
	}
	emit("── the pod is gone: these lines come from the log archive ──")
	for _, l := range lines {
		emit(l)
	}
	return nil
}

// Stream follows the pods of the run's steps.
func (p *PodLogs) Stream(ctx context.Context, key client.ObjectKey, step string, emit func(string)) error {
	wait := p.Wait
	if wait == 0 {
		wait = time.Second
	}
	pod := func(st tfv1.StepStatus) string { return st.PodName }
	return follow(ctx, p.Client, key, step, wait, pod, func(ctx context.Context, run *tfv1.Run, stepName, podName string, emit func(string)) error {
		for {
			req := p.Clientset.CoreV1().Pods(key.Namespace).GetLogs(podName, &corev1.PodLogOptions{
				Container: executor.ContainerName,
				Follow:    true,
			})
			stream, err := req.Stream(ctx)
			if apierrors.IsNotFound(err) {
				return p.archived(ctx, run, stepName, podName, emit)
			}
			if apierrors.IsBadRequest(err) {
				// the container is still being created
				if err := sleep(ctx, wait); err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return err
			}
			defer func() { _ = stream.Close() }()
			scanner := bufio.NewScanner(stream)
			scanner.Buffer(make([]byte, 64*1024), 1024*1024)
			for scanner.Scan() {
				emit(scanner.Text())
			}
			return scanner.Err()
		}
	}, emit)
}

// DemoLogs replays the simulated log lines of demo runs.
type DemoLogs struct {
	Client   client.Client
	Executor *executor.DemoExecutor
	Wait     time.Duration
}

// Stream emits new demo lines as the simulated steps move forward.
func (d *DemoLogs) Stream(ctx context.Context, key client.ObjectKey, step string, emit func(string)) error {
	wait := d.Wait
	if wait == 0 {
		wait = 300 * time.Millisecond
	}
	job := func(st tfv1.StepStatus) string { return st.JobName }
	return follow(ctx, d.Client, key, step, wait, job, func(ctx context.Context, run *tfv1.Run, name, jobName string, emit func(string)) error {
		sent := 0
		for {
			lines := d.Executor.Logs(run, jobName)
			for ; sent < len(lines); sent++ {
				emit(lines[sent])
			}
			var fresh tfv1.Run
			if err := d.Client.Get(ctx, key, &fresh); err != nil {
				return err
			}
			if stepDone(&fresh, name) {
				// the executor may have more lines than the status shows yet
				if rest := d.Executor.Logs(&fresh, jobName); len(rest) > sent {
					for _, l := range rest[sent:] {
						emit(l)
					}
				}
				return nil
			}
			if err := sleep(ctx, wait); err != nil {
				return err
			}
		}
	}, emit)
}

func stepDone(run *tfv1.Run, name string) bool {
	if run.Status.Phase.Finished() {
		return true
	}
	for _, st := range viewSteps(run) {
		if st.Name == name {
			return st.Phase.Finished()
		}
	}
	return false
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
