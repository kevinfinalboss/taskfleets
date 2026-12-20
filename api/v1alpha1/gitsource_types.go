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

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// Labels and annotations on the objects a GitSource applies.
const (
	// LabelGitSource names the GitSource that manages the object.
	LabelGitSource = "taskfleets.com/git-source"
	// AnnotationGitPath is the file the object came from, relative to the
	// repository root.
	AnnotationGitPath = "taskfleets.com/git-path"
	// AnnotationGitCommit is the commit the object was last applied from.
	AnnotationGitCommit = "taskfleets.com/git-commit"
	// AnnotationSyncRequested asks for a sync now; set it to any new value,
	// such as the current time.
	AnnotationSyncRequested = "taskfleets.com/sync-requested"
)

// GitSourceSpec says which repository holds a project's runbooks.
type GitSourceSpec struct {
	// URL of the repository, such as https://github.com/acme/runbooks.
	// Private repositories need the taskfleets GitHub App installed.
	// +kubebuilder:validation:Pattern=`^https://github\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/?$`
	URL string `json:"url"`

	// Branch to read, and to open pull requests against.
	// +kubebuilder:default=main
	// +kubebuilder:validation:MinLength=1
	// +optional
	Branch string `json:"branch,omitempty"`

	// Path of the directory with the runbooks, relative to the repository
	// root. Folders under it become folders in the catalog.
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9 ._/-]*$`
	// +optional
	Path string `json:"path,omitempty"`

	// IntervalSeconds between syncs.
	// +kubebuilder:validation:Minimum=30
	// +kubebuilder:default=300
	// +optional
	IntervalSeconds int64 `json:"intervalSeconds,omitempty"`

	// Suspend stops syncing; what was applied stays.
	// +optional
	Suspend bool `json:"suspend,omitempty"`
}

// SyncProblem is a file or object the last sync could not apply.
type SyncProblem struct {
	// Path of the file, relative to the repository root.
	Path string `json:"path"`
	// Object, as kind/name, when the problem is about one object.
	// +optional
	Object string `json:"object,omitempty"`
	// Message says what is wrong.
	Message string `json:"message"`
}

// PullRequest is an open pull request taskfleets opened.
type PullRequest struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	// Author is the taskfleets user who asked for it.
	// +optional
	Author string `json:"author,omitempty"`
}

// GitSourceStatus is what the last sync did.
type GitSourceStatus struct {
	// Commit the objects were last applied from.
	// +optional
	Commit string `json:"commit,omitempty"`

	// LastSyncTime is when the last sync finished.
	// +optional
	LastSyncTime *metav1.Time `json:"lastSyncTime,omitempty"`

	// Runbooks, Schedules and Webhooks applied by the last sync.
	// +optional
	Runbooks int32 `json:"runbooks,omitempty"`
	// +optional
	Schedules int32 `json:"schedules,omitempty"`
	// +optional
	Webhooks int32 `json:"webhooks,omitempty"`

	// Problems with files or objects that were skipped; the rest applied.
	// +optional
	// +listType=atomic
	Problems []SyncProblem `json:"problems,omitempty"`

	// Message is set when the whole sync failed, such as a repository
	// taskfleets cannot read.
	// +optional
	Message string `json:"message,omitempty"`

	// PullRequests taskfleets opened that are still open.
	// +optional
	// +listType=atomic
	PullRequests []PullRequest `json:"pullRequests,omitempty"`

	// SyncRequested is the last sync-requested annotation handled.
	// +optional
	SyncRequested string `json:"syncRequested,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=gits
// +kubebuilder:printcolumn:name="URL",type=string,JSONPath=`.spec.url`
// +kubebuilder:printcolumn:name="Branch",type=string,JSONPath=`.spec.branch`
// +kubebuilder:printcolumn:name="Commit",type=string,JSONPath=`.status.commit`
// +kubebuilder:printcolumn:name="Runbooks",type=integer,JSONPath=`.status.runbooks`
// +kubebuilder:printcolumn:name="Synced",type=date,JSONPath=`.status.lastSyncTime`

// GitSource keeps the Runbooks, Schedules and Webhooks of its namespace in
// step with a directory of a Git repository. It only ever applies those kinds,
// and only in its own namespace.
type GitSource struct {
	metav1.TypeMeta `json:",inline"`

	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// +required
	Spec GitSourceSpec `json:"spec"`

	// +optional
	Status GitSourceStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// GitSourceList contains a list of GitSource.
type GitSourceList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []GitSource `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(scheme *runtime.Scheme) error {
		scheme.AddKnownTypes(SchemeGroupVersion, &GitSource{}, &GitSourceList{})
		return nil
	})
}
