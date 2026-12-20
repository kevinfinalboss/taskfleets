package web

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/executor"
)

func fakeClient(objs ...client.Object) client.Client {
	s := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(s)
	_ = tfv1.AddToScheme(s)
	return fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).WithStatusSubresource(&tfv1.Run{}).Build()
}

func collect(t *testing.T, src LogSource, key client.ObjectKey) ([]string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var lines []string
	err := src.Stream(ctx, key, "", func(l string) { lines = append(lines, l) })
	return lines, err
}

func TestPodLogsEndsAtOnceWhenTheRunFailedBeforeAPod(t *testing.T) {
	run := &tfv1.Run{
		ObjectMeta: metav1.ObjectMeta{Name: "r", Namespace: "ops"},
		Status:     tfv1.RunStatus{Phase: tfv1.RunFailed, Reason: tfv1.ReasonInvalidParams},
	}
	src := &PodLogs{Client: fakeClient(run), Clientset: k8sfake.NewClientset()}
	lines, err := collect(t, src, client.ObjectKeyFromObject(run))
	if err != nil || len(lines) != 0 {
		t.Fatalf("lines=%v err=%v", lines, err)
	}
}

func TestPodLogsReadsThePod(t *testing.T) {
	run := &tfv1.Run{
		ObjectMeta: metav1.ObjectMeta{Name: "r", Namespace: "ops"},
		Status:     tfv1.RunStatus{Phase: tfv1.RunSucceeded, PodName: "r-pod"},
	}
	// the fake clientset answers every log request with "fake logs"
	src := &PodLogs{Client: fakeClient(run), Clientset: k8sfake.NewClientset()}
	lines, err := collect(t, src, client.ObjectKeyFromObject(run))
	if err != nil || len(lines) != 1 || lines[0] != "fake logs" {
		t.Fatalf("lines=%v err=%v", lines, err)
	}
}

func TestPodLogsWaitsForThePod(t *testing.T) {
	run := &tfv1.Run{ObjectMeta: metav1.ObjectMeta{Name: "r", Namespace: "ops"}}
	c := fakeClient(run)
	go func() {
		time.Sleep(30 * time.Millisecond)
		var r tfv1.Run
		_ = c.Get(context.Background(), client.ObjectKeyFromObject(run), &r)
		r.Status = tfv1.RunStatus{Phase: tfv1.RunRunning, PodName: "r-pod"}
		_ = c.Status().Update(context.Background(), &r)
		time.Sleep(30 * time.Millisecond)
		_ = c.Get(context.Background(), client.ObjectKeyFromObject(run), &r)
		r.Status.Phase = tfv1.RunSucceeded
		_ = c.Status().Update(context.Background(), &r)
	}()
	src := &PodLogs{Client: c, Clientset: k8sfake.NewClientset(), Wait: 10 * time.Millisecond}
	lines, err := collect(t, src, client.ObjectKeyFromObject(run))
	if err != nil || len(lines) != 1 {
		t.Fatalf("lines=%v err=%v", lines, err)
	}
}

func TestPodLogsStopsWhenTheClientLeaves(t *testing.T) {
	run := &tfv1.Run{ObjectMeta: metav1.ObjectMeta{Name: "r", Namespace: "ops"}}
	src := &PodLogs{Client: fakeClient(run), Clientset: k8sfake.NewClientset(), Wait: 10 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := src.Stream(ctx, client.ObjectKeyFromObject(run), "", func(string) {}); err == nil {
		t.Error("want the context error")
	}
}

func TestDemoLogsReplaysTheWholeRun(t *testing.T) {
	now := time.Now()
	demo := executor.NewDemoExecutor()
	demo.Now = func() time.Time { return now }
	run := &tfv1.Run{
		ObjectMeta: metav1.ObjectMeta{Name: "hello-abc", Namespace: "ops"},
		Spec:       tfv1.RunSpec{RunbookRef: "hello"},
	}
	if err := demo.Start(context.Background(), run, executor.Step{Name: "main", JobName: executor.JobName(run.Name)}); err != nil {
		t.Fatal(err)
	}
	// jump to the end and mark the run finished, as the controller would
	now = now.Add(time.Minute)
	run.Status.Phase = tfv1.RunSucceeded
	run.Status.JobName = executor.JobName(run.Name)
	src := &DemoLogs{Client: fakeClient(run), Executor: demo, Wait: time.Millisecond}
	lines, err := collect(t, src, client.ObjectKeyFromObject(run))
	if err != nil {
		t.Fatal(err)
	}
	want := demo.Logs(run, executor.JobName(run.Name))
	if len(lines) != len(want) || len(lines) < 3 {
		t.Fatalf("got %d lines, want %d: %v", len(lines), len(want), lines)
	}
}

func stepsRun() *tfv1.Run {
	return &tfv1.Run{
		ObjectMeta: metav1.ObjectMeta{Name: "r", Namespace: "ops"},
		Status: tfv1.RunStatus{Phase: tfv1.RunFailed, Steps: []tfv1.StepStatus{
			{Name: "build", Phase: tfv1.StepSucceeded, PodName: "r-build-pod"},
			{Name: "tell", Phase: tfv1.StepSucceeded, RunName: "r-tell"},
			{Name: "deploy", Phase: tfv1.StepFailed, PodName: "r-deploy-pod"},
			{Name: "smoke", Phase: tfv1.StepSkipped, Message: "skipped: a step before it failed"},
		}},
	}
}

func TestPodLogsWalksEveryStep(t *testing.T) {
	run := stepsRun()
	src := &PodLogs{Client: fakeClient(run), Clientset: k8sfake.NewClientset(), Wait: time.Millisecond}
	lines, err := collect(t, src, client.ObjectKeyFromObject(run))
	want := []string{
		"── step build ──", "fake logs",
		"── step tell ran as run r-tell; its logs are on that run ──",
		"── step deploy ──", "fake logs",
		"── step smoke: skipped: a step before it failed ──",
	}
	if err != nil || !slices.Equal(lines, want) {
		t.Fatalf("lines=%q err=%v", lines, err)
	}
}

func TestPodLogsOfOneStep(t *testing.T) {
	run := stepsRun()
	src := &PodLogs{Client: fakeClient(run), Clientset: k8sfake.NewClientset(), Wait: time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var lines []string
	err := src.Stream(ctx, client.ObjectKeyFromObject(run), "deploy", func(l string) { lines = append(lines, l) })
	if err != nil || !slices.Equal(lines, []string{"fake logs"}) {
		t.Fatalf("lines=%q err=%v", lines, err)
	}
	err = src.Stream(ctx, client.ObjectKeyFromObject(run), "nope", func(string) {})
	if !errors.Is(err, ErrNoStep) {
		t.Errorf("err = %v, want ErrNoStep", err)
	}
}

func TestPodLogsFollowsTheNextAttemptOfTheLastStep(t *testing.T) {
	run := &tfv1.Run{
		ObjectMeta: metav1.ObjectMeta{Name: "r", Namespace: "ops"},
		Status: tfv1.RunStatus{Phase: tfv1.RunRunning, Steps: []tfv1.StepStatus{
			{Name: "main", Phase: tfv1.StepRunning, PodName: "r-1"},
		}},
	}
	c := fakeClient(run)
	go func() {
		// the first pod fails, a retry starts, then the step succeeds
		time.Sleep(40 * time.Millisecond)
		var r tfv1.Run
		_ = c.Get(context.Background(), client.ObjectKeyFromObject(run), &r)
		r.Status.Steps[0].PodName = "r-2"
		_ = c.Status().Update(context.Background(), &r)
		time.Sleep(40 * time.Millisecond)
		_ = c.Get(context.Background(), client.ObjectKeyFromObject(run), &r)
		r.Status.Phase = tfv1.RunSucceeded
		r.Status.Steps[0].Phase = tfv1.StepSucceeded
		_ = c.Status().Update(context.Background(), &r)
	}()
	src := &PodLogs{Client: c, Clientset: k8sfake.NewClientset(), Wait: 5 * time.Millisecond}
	lines, err := collect(t, src, client.ObjectKeyFromObject(run))
	want := []string{"fake logs", "── step main, next attempt ──", "fake logs"}
	if err != nil || !slices.Equal(lines, want) {
		t.Fatalf("lines=%q err=%v", lines, err)
	}
}
