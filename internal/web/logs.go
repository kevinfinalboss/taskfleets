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

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/executor"
)

// ErrLogsGone means the run's pod, and with it the logs, no longer exists.
var ErrLogsGone = errors.New("the logs of this run are no longer available")

// LogSource streams the log lines of a run until it ends or ctx is done.
type LogSource interface {
	Stream(ctx context.Context, run client.ObjectKey, emit func(line string)) error
}

// PodLogs follows the logs of the run's pod.
type PodLogs struct {
	Client    client.Client
	Clientset kubernetes.Interface
	// Wait is how often to check for a pod that has not started yet.
	Wait time.Duration
}

// Stream waits for the pod to exist and start, then follows its logs.
func (p *PodLogs) Stream(ctx context.Context, key client.ObjectKey, emit func(string)) error {
	wait := p.Wait
	if wait == 0 {
		wait = time.Second
	}
	for {
		var run tfv1.Run
		if err := p.Client.Get(ctx, key, &run); err != nil {
			return err
		}
		if run.Status.PodName == "" {
			if run.Status.Phase.Finished() {
				// failed before a pod existed, e.g. invalid params
				return nil
			}
			if err := sleep(ctx, wait); err != nil {
				return err
			}
			continue
		}

		req := p.Clientset.CoreV1().Pods(key.Namespace).GetLogs(run.Status.PodName, &corev1.PodLogOptions{
			Container: executor.ContainerName,
			Follow:    true,
		})
		stream, err := req.Stream(ctx)
		if apierrors.IsNotFound(err) {
			return ErrLogsGone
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
}

// DemoLogs replays the simulated log lines of demo runs.
type DemoLogs struct {
	Client   client.Client
	Executor *executor.DemoExecutor
	Wait     time.Duration
}

// Stream emits new demo lines as the simulated run moves forward.
func (d *DemoLogs) Stream(ctx context.Context, key client.ObjectKey, emit func(string)) error {
	wait := d.Wait
	if wait == 0 {
		wait = 300 * time.Millisecond
	}
	sent := 0
	for {
		var run tfv1.Run
		if err := d.Client.Get(ctx, key, &run); err != nil {
			return err
		}
		lines := d.Executor.Logs(&run)
		for ; sent < len(lines); sent++ {
			emit(lines[sent])
		}
		if run.Status.Phase.Finished() {
			// the executor may have more lines than the status shows yet
			if rest := d.Executor.Logs(&run); len(rest) > sent {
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
