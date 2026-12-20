package controller

import (
	"context"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/params"
)

// ConcurrencyKey is what runs of a runbook with a concurrency rule are
// compared by: the values of its key params, defaults included. Runs with
// the same key take turns.
func ConcurrencyKey(rb *tfv1.Runbook, values map[string]string) string {
	c := rb.Spec.Concurrency
	if c == nil {
		return ""
	}
	resolved, err := params.Resolve(rb.Spec.Params, values)
	if err != nil {
		resolved = values
	}
	parts := make([]string, 0, len(c.KeyParams))
	for _, k := range c.KeyParams {
		parts = append(parts, k+"="+resolved[k])
	}
	return strings.Join(parts, "\x00")
}

// ahead reports whether a comes before b in the queue.
func ahead(a, b *tfv1.Run) bool {
	if !a.CreationTimestamp.Equal(&b.CreationTimestamp) {
		return a.CreationTimestamp.Before(&b.CreationTimestamp)
	}
	return a.Name < b.Name
}

// Blocker is the run that keeps run from starting under its runbook's
// concurrency rule: one of the same key that is going or, with Queue, that
// waits longer. Nil when the run may start.
func Blocker(ctx context.Context, reader client.Reader, rb *tfv1.Runbook, run *tfv1.Run) (*tfv1.Run, error) {
	c := rb.Spec.Concurrency
	if c == nil || c.Policy == tfv1.RunsAllow || c.Policy == "" {
		return nil, nil
	}
	var list tfv1.RunList
	// by spec, not label: runs made with kubectl get the label only once
	// the controller adopts them
	if err := reader.List(ctx, &list, client.InNamespace(run.Namespace)); err != nil {
		return nil, err
	}
	key := ConcurrencyKey(rb, run.Spec.Params)
	var queued *tfv1.Run
	for i := range list.Items {
		other := &list.Items[i]
		if other.Name == run.Name || other.Spec.RunbookRef != rb.Name ||
			other.Status.Phase.Finished() || other.Spec.Cancel != nil {
			continue
		}
		// a step may run its own runbook: never wait for the run above
		if p := run.Spec.Parent; p != nil && p.Run == other.Name {
			continue
		}
		if ConcurrencyKey(rb, other.Spec.Params) != key {
			continue
		}
		if started(other) {
			return other, nil
		}
		// runs held for approval do not hold the queue
		if c.Policy == tfv1.RunsQueue && other.Status.Phase != tfv1.RunAwaitingApproval && ahead(other, run) {
			if queued == nil || ahead(other, queued) {
				queued = other
			}
		}
	}
	if queued != nil {
		return queued, nil
	}
	return nil, nil
}
