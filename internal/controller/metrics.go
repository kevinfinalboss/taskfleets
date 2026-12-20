package controller

import (
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
)

const (
	lNamespace = "namespace"
	lRunbook   = "runbook"
	lPhase     = "phase"
)

var (
	runsFinished = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "taskfleets_runs_finished_total",
		Help: "Runs that reached a final phase, by runbook, phase and reason.",
	}, []string{lNamespace, lRunbook, lPhase, "reason"})

	runDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "taskfleets_run_duration_seconds",
		Help:    "How long runs took from the pod starting to the end.",
		Buckets: []float64{1, 5, 15, 30, 60, 120, 300, 600, 1800, 3600},
	}, []string{lNamespace, lRunbook, lPhase})

	approvalWait = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "taskfleets_approval_wait_seconds",
		Help:    "How long runs waited for an approval decision.",
		Buckets: []float64{30, 60, 300, 900, 1800, 3600, 4 * 3600, 24 * 3600},
	}, []string{lNamespace, lRunbook, "approved"})

	schedulesFired = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "taskfleets_schedule_runs_total",
		Help: "Runs started by schedules, and runs they skipped.",
	}, []string{lNamespace, "schedule", "outcome"})
)

// RegisterMetrics adds the taskfleets metrics to the manager's registry. The
// runs gauge is read from the cache at each scrape.
func RegisterMetrics(c client.Reader) {
	ctrlmetrics.Registry.MustRegister(runsFinished, runDuration, approvalWait, schedulesFired, &runsCollector{c: c})
}

// recordFinished counts a run that just reached a final phase.
func recordFinished(run *tfv1.Run) {
	runsFinished.WithLabelValues(run.Namespace, run.Spec.RunbookRef, string(run.Status.Phase), run.Status.Reason).Inc()
	if run.Status.StartTime != nil && run.Status.CompletionTime != nil {
		d := run.Status.CompletionTime.Sub(run.Status.StartTime.Time).Seconds()
		runDuration.WithLabelValues(run.Namespace, run.Spec.RunbookRef, string(run.Status.Phase)).Observe(d)
	}
}

var runsDesc = prometheus.NewDesc("taskfleets_runs",
	"Runs that exist now, by runbook and phase.", []string{lNamespace, lRunbook, lPhase}, nil)

type runsCollector struct{ c client.Reader }

func (rc *runsCollector) Describe(ch chan<- *prometheus.Desc) { ch <- runsDesc }

func (rc *runsCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var runs tfv1.RunList
	if err := rc.c.List(ctx, &runs); err != nil {
		ch <- prometheus.NewInvalidMetric(runsDesc, err)
		return
	}
	type k struct{ ns, rb, phase string }
	counts := map[k]int{}
	for _, r := range runs.Items {
		phase := r.Status.Phase
		if phase == "" {
			phase = tfv1.RunPending
		}
		counts[k{r.Namespace, r.Spec.RunbookRef, string(phase)}]++
	}
	for key, n := range counts {
		ch <- prometheus.MustNewConstMetric(runsDesc, prometheus.GaugeValue, float64(n), key.ns, key.rb, key.phase)
	}
}
