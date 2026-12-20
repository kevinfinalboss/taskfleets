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

// ConcurrencyPolicy says what to do when a scheduled run is due while the
// previous one is still going.
// +kubebuilder:validation:Enum=Allow;Forbid
type ConcurrencyPolicy string

const (
	// ConcurrencyAllow starts the new run anyway.
	ConcurrencyAllow ConcurrencyPolicy = "Allow"
	// ConcurrencyForbid skips the new run.
	ConcurrencyForbid ConcurrencyPolicy = "Forbid"
)

// ScheduleSpec runs a runbook on a cron schedule.
type ScheduleSpec struct {
	// RunbookRef is the runbook to run, in the same namespace.
	// +kubebuilder:validation:MinLength=1
	RunbookRef string `json:"runbookRef"`

	// Cron is a standard five-field cron expression, such as "0 3 * * *",
	// or a shortcut such as "@hourly".
	// +kubebuilder:validation:MinLength=1
	Cron string `json:"cron"`

	// TimeZone is an IANA name such as "America/Sao_Paulo". Defaults to UTC.
	// +optional
	TimeZone string `json:"timeZone,omitempty"`

	// Params are the values passed to each run.
	// +optional
	// +kubebuilder:validation:MaxProperties=64
	Params map[string]string `json:"params,omitempty"`

	// Suspend pauses the schedule without deleting it.
	// +optional
	Suspend bool `json:"suspend,omitempty"`

	// ConcurrencyPolicy says whether a run may start while the previous one
	// is still going.
	// +optional
	// +kubebuilder:default=Forbid
	ConcurrencyPolicy ConcurrencyPolicy `json:"concurrencyPolicy,omitempty"`

	// StartingDeadlineSeconds is how late a run may start, for example after
	// taskfleets was down. Older missed runs are skipped.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=300
	StartingDeadlineSeconds int64 `json:"startingDeadlineSeconds,omitempty"`
}

// ScheduleStatus is what the schedule did last and will do next.
type ScheduleStatus struct {
	// LastScheduleTime is when a run was last due.
	// +optional
	LastScheduleTime *metav1.Time `json:"lastScheduleTime,omitempty"`

	// NextScheduleTime is when the next run is due.
	// +optional
	NextScheduleTime *metav1.Time `json:"nextScheduleTime,omitempty"`

	// LastRunName is the run it started last.
	// +optional
	LastRunName string `json:"lastRunName,omitempty"`

	// Message explains a problem, such as an invalid cron expression, or why
	// the last run was skipped.
	// +optional
	Message string `json:"message,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:validation:XValidation:rule="self.metadata.name.size() <= 63",message="schedule names are at most 63 characters"
// +kubebuilder:resource:shortName=sched
// +kubebuilder:printcolumn:name="Runbook",type=string,JSONPath=`.spec.runbookRef`
// +kubebuilder:printcolumn:name="Cron",type=string,JSONPath=`.spec.cron`
// +kubebuilder:printcolumn:name="Suspended",type=boolean,JSONPath=`.spec.suspend`
// +kubebuilder:printcolumn:name="Next",type=date,JSONPath=`.status.nextScheduleTime`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// Schedule runs a Runbook on a cron schedule.
type Schedule struct {
	metav1.TypeMeta `json:",inline"`

	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// +required
	Spec ScheduleSpec `json:"spec"`

	// +optional
	Status ScheduleStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// ScheduleList contains a list of Schedule.
type ScheduleList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Schedule `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(scheme *runtime.Scheme) error {
		scheme.AddKnownTypes(SchemeGroupVersion, &Schedule{}, &ScheduleList{})
		return nil
	})
}
