/*
Copyright 2026 Kevin Gomes.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"fmt"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/github"
	"github.com/kevinfinalboss/taskfleets/internal/gitsync"
)

// FieldOwner is the server-side apply manager of what a GitSource applies.
const FieldOwner = "taskfleets-gitsync"

// RepoReader reads the YAML files of a directory at the tip of a branch.
type RepoReader interface {
	Read(ctx context.Context, url, branch, dir string) (commit string, files []gitsync.File, err error)
}

// PullRequestLister lists the open pull requests taskfleets opened.
type PullRequestLister interface {
	OpenPullRequests(ctx context.Context, repo github.Repo, base string) ([]github.PullRequest, error)
}

// GitSourceReconciler applies a repository's Runbooks and Schedules to the
// GitSource's namespace, and removes the ones the repository no longer has.
type GitSourceReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	Reader RepoReader
	// PullRequests is nil when no GitHub App is configured.
	PullRequests PullRequestLister
	Recorder     events.EventRecorder
	Now          func() time.Time
}

// +kubebuilder:rbac:groups=taskfleets.com,resources=gitsources,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=taskfleets.com,resources=gitsources/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=taskfleets.com,resources=runbooks,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=taskfleets.com,resources=schedules,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=taskfleets.com,resources=webhooks,verbs=get;list;watch;create;update;patch;delete

// Reconcile syncs one GitSource.
func (r *GitSourceReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	var gs tfv1.GitSource
	if err := r.Get(ctx, req.NamespacedName, &gs); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if gs.Spec.Suspend {
		return ctrl.Result{}, nil
	}
	interval := time.Duration(gs.Spec.IntervalSeconds) * time.Second
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	branch := gs.Spec.Branch
	if branch == "" {
		branch = "main"
	}
	before := gs.Status.DeepCopy()
	gs.Status.SyncRequested = gs.Annotations[tfv1.AnnotationSyncRequested]

	commit, files, err := r.Reader.Read(ctx, gs.Spec.URL, branch, gs.Spec.Path)
	if err != nil {
		log.Info("sync failed", "error", err.Error())
		gs.Status.Message = err.Error()
		r.event(&gs, corev1.EventTypeWarning, "SyncFailed", "Sync", err.Error())
		return ctrl.Result{RequeueAfter: interval}, r.saveStatus(ctx, &gs, before)
	}

	parsed := gitsync.Parse(gitsync.Source{Namespace: gs.Namespace, Name: gs.Name, Dir: gs.Spec.Path, Commit: commit}, files)
	problems := parsed.Problems
	want := map[string]bool{}
	var runbooks, schedules, webhooks int32
	for _, obj := range parsed.Objects {
		kind := obj.GetObjectKind().GroupVersionKind().Kind
		key := kind + "/" + obj.GetName()
		want[key] = true
		if msg := r.apply(ctx, &gs, obj); msg != "" {
			problems = append(problems, tfv1.SyncProblem{
				Path: obj.GetAnnotations()[tfv1.AnnotationGitPath], Object: key, Message: msg,
			})
			continue
		}
		switch kind {
		case "Runbook":
			runbooks++
		case "Webhook":
			webhooks++
		default:
			schedules++
		}
	}
	if err := r.prune(ctx, &gs, want, parsed.BrokenFiles); err != nil {
		return ctrl.Result{}, err
	}

	if r.PullRequests != nil {
		if repo, err := github.ParseURL(gs.Spec.URL); err == nil {
			if prs, err := r.PullRequests.OpenPullRequests(ctx, repo, branch); err == nil {
				gs.Status.PullRequests = pullRequests(prs)
			} else {
				log.Info("listing pull requests failed", "error", err.Error())
			}
		}
	}

	now := metav1.NewTime(r.now())
	gs.Status.Commit = commit
	gs.Status.LastSyncTime = &now
	gs.Status.Runbooks, gs.Status.Schedules, gs.Status.Webhooks = runbooks, schedules, webhooks
	gs.Status.Problems = problems
	gs.Status.Message = ""
	if before.Commit != commit {
		r.event(&gs, corev1.EventTypeNormal, "Synced", "Sync",
			fmt.Sprintf("applied %d runbooks, %d schedules and %d webhooks from %s", runbooks, schedules, webhooks, short(commit)))
	}
	return ctrl.Result{RequeueAfter: interval}, r.saveStatus(ctx, &gs, before)
}

// apply creates or updates one object, unless something else owns it.
func (r *GitSourceReconciler) apply(ctx context.Context, gs *tfv1.GitSource, obj client.Object) string {
	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(obj.GetObjectKind().GroupVersionKind())
	err := r.Get(ctx, client.ObjectKeyFromObject(obj), existing)
	switch {
	case err == nil && existing.GetLabels()[tfv1.LabelGitSource] != gs.Name:
		return "already exists and is not managed by this GitSource; delete it or pick another name"
	case err != nil && !apierrors.IsNotFound(err):
		return err.Error()
	}
	if err := controllerutil.SetControllerReference(gs, obj, r.Scheme); err != nil {
		return err.Error()
	}
	u, err := toApply(obj)
	if err != nil {
		return err.Error()
	}
	if err := r.Apply(ctx, client.ApplyConfigurationFromUnstructured(u), client.FieldOwner(FieldOwner), client.ForceOwnership); err != nil {
		return err.Error()
	}
	return ""
}

// toApply is the object as an apply request: only what Git says.
func toApply(obj client.Object) (*unstructured.Unstructured, error) {
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		return nil, err
	}
	delete(m, "status")
	if meta, ok := m["metadata"].(map[string]any); ok {
		delete(meta, "creationTimestamp")
	}
	return &unstructured.Unstructured{Object: m}, nil
}

// prune deletes what this source applied before but no longer has. Objects
// from files that failed to read stay, so a typo does not delete a runbook.
func (r *GitSourceReconciler) prune(ctx context.Context, gs *tfv1.GitSource, want, broken map[string]bool) error {
	sel := client.MatchingLabels{tfv1.LabelGitSource: gs.Name}
	var rbs tfv1.RunbookList
	if err := r.List(ctx, &rbs, client.InNamespace(gs.Namespace), sel); err != nil {
		return err
	}
	var scs tfv1.ScheduleList
	if err := r.List(ctx, &scs, client.InNamespace(gs.Namespace), sel); err != nil {
		return err
	}
	var whs tfv1.WebhookList
	if err := r.List(ctx, &whs, client.InNamespace(gs.Namespace), sel); err != nil {
		return err
	}
	var stale []client.Object
	for i := range whs.Items {
		if !want["Webhook/"+whs.Items[i].Name] {
			stale = append(stale, &whs.Items[i])
		}
	}
	for i := range rbs.Items {
		if !want["Runbook/"+rbs.Items[i].Name] {
			stale = append(stale, &rbs.Items[i])
		}
	}
	for i := range scs.Items {
		if !want["Schedule/"+scs.Items[i].Name] {
			stale = append(stale, &scs.Items[i])
		}
	}
	for _, obj := range stale {
		if broken[obj.GetAnnotations()[tfv1.AnnotationGitPath]] {
			continue
		}
		if err := r.Delete(ctx, obj); client.IgnoreNotFound(err) != nil {
			return err
		}
		r.event(gs, corev1.EventTypeNormal, "Pruned", "Prune",
			fmt.Sprintf("deleted %s/%s, which is no longer in the repository", kindOf(obj), obj.GetName()))
	}
	return nil
}

func kindOf(obj client.Object) string {
	switch obj.(type) {
	case *tfv1.Runbook:
		return "Runbook"
	case *tfv1.Webhook:
		return "Webhook"
	}
	return "Schedule"
}

func pullRequests(prs []github.PullRequest) []tfv1.PullRequest {
	out := make([]tfv1.PullRequest, 0, len(prs))
	for _, pr := range prs {
		out = append(out, tfv1.PullRequest{Number: pr.Number, Title: pr.Title, URL: pr.URL, Author: github.AuthorOf(pr.Body)})
	}
	slices.SortFunc(out, func(a, b tfv1.PullRequest) int { return b.Number - a.Number })
	return out
}

func short(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}

func (r *GitSourceReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *GitSourceReconciler) event(gs *tfv1.GitSource, kind, reason, action, note string) {
	if r.Recorder != nil {
		r.Recorder.Eventf(gs, nil, kind, reason, action, "%s", note)
	}
}

func (r *GitSourceReconciler) saveStatus(ctx context.Context, gs *tfv1.GitSource, before *tfv1.GitSourceStatus) error {
	if equalSyncStatus(before, &gs.Status) {
		return nil
	}
	return r.Status().Update(ctx, gs)
}

// equalSyncStatus ignores the sync time, so a sync that changed nothing does
// not write the status every interval.
func equalSyncStatus(a, b *tfv1.GitSourceStatus) bool {
	x, y := a.DeepCopy(), b.DeepCopy()
	if x.LastSyncTime != nil && y.LastSyncTime != nil && y.LastSyncTime.Sub(x.LastSyncTime.Time) < time.Hour {
		x.LastSyncTime, y.LastSyncTime = nil, nil
	}
	return apiequality.Semantic.DeepEqual(x, y)
}

// SetupWithManager runs a sync when the spec changes or a sync is requested,
// and otherwise every interval.
func (r *GitSourceReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&tfv1.GitSource{}, builder.WithPredicates(predicate.Or(
			predicate.GenerationChangedPredicate{}, predicate.AnnotationChangedPredicate{}))).
		Named("gitsource").
		Complete(r)
}
