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

// RunPhase is where a run is in its life.
// +kubebuilder:validation:Enum=Pending;AwaitingApproval;Running;Succeeded;Failed
type RunPhase string

const (
	RunPending          RunPhase = "Pending"
	RunAwaitingApproval RunPhase = "AwaitingApproval"
	RunRunning          RunPhase = "Running"
	RunSucceeded        RunPhase = "Succeeded"
	RunFailed           RunPhase = "Failed"
)

// Finished reports whether the phase is final.
func (p RunPhase) Finished() bool {
	return p == RunSucceeded || p == RunFailed
}

// Reasons a run failed, set in status.reason.
const (
	ReasonRunbookNotFound = "RunbookNotFound"
	ReasonInvalidParams   = "InvalidParams"
	ReasonTimeout         = "Timeout"
	ReasonExitCode        = "ExitCode"
	ReasonPodFailed       = "PodFailed"
	ReasonRejected        = "Rejected"
	ReasonCancelled       = "Cancelled"
	ReasonStepFailed      = "StepFailed"
	ReasonTooDeep         = "TooDeep"
	ReasonBusy            = "Busy"
)

// RunSpec is one execution of a runbook. What to run cannot change after
// creation; only the approval decision and a cancel request can be added, once.
// +kubebuilder:validation:XValidation:rule="self.runbookRef == oldSelf.runbookRef && has(self.params) == has(oldSelf.params) && (!has(self.params) || self.params == oldSelf.params) && has(self.requestedBy) == has(oldSelf.requestedBy) && (!has(self.requestedBy) || self.requestedBy == oldSelf.requestedBy)",message="a run cannot change; start a new one"
// +kubebuilder:validation:XValidation:rule="has(self.secretParams) == has(oldSelf.secretParams) && (!has(self.secretParams) || self.secretParams == oldSelf.secretParams) && has(self.parent) == has(oldSelf.parent) && (!has(self.parent) || self.parent == oldSelf.parent) && has(self.trigger) == has(oldSelf.trigger) && (!has(self.trigger) || self.trigger == oldSelf.trigger)",message="a run cannot change; start a new one"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.approval) || (has(self.approval) && self.approval == oldSelf.approval)",message="the approval decision is final"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.cancel) || (has(self.cancel) && self.cancel == oldSelf.cancel)",message="the run is already cancelled"
type RunSpec struct {
	// RunbookRef is the name of the runbook to run, in the same namespace.
	// +kubebuilder:validation:MinLength=1
	RunbookRef string `json:"runbookRef"`

	// Params are the values of the runbook's parameters.
	// +optional
	// +kubebuilder:validation:MaxProperties=64
	Params map[string]string `json:"params,omitempty"`

	// RequestedBy records who started the run.
	// +optional
	// +kubebuilder:validation:MaxLength=253
	RequestedBy string `json:"requestedBy,omitempty"`

	// Approval is the decision on a run whose runbook needs approval.
	// +optional
	Approval *Decision `json:"approval,omitempty"`

	// Cancel asks to stop the run.
	// +optional
	Cancel *CancelRequest `json:"cancel,omitempty"`

	// SecretParams holds the values of the runbook's secret params.
	// +optional
	SecretParams *SecretParams `json:"secretParams,omitempty"`

	// Parent is set on runs a step of another run started.
	// +optional
	Parent *ParentRun `json:"parent,omitempty"`

	// Trigger says what started the run, when it was not a person.
	// +optional
	// +kubebuilder:validation:MaxLength=253
	Trigger string `json:"trigger,omitempty"`
}

// SecretParams points to the Secret, in the run's namespace, that holds the
// values of secret params, one key per param.
type SecretParams struct {
	// +kubebuilder:validation:MinLength=1
	SecretName string `json:"secretName"`

	// Names of the params the Secret has a value for.
	// +listType=set
	Names []string `json:"names"`
}

// ParentRun is the run, and its step, that started a run.
type ParentRun struct {
	// +kubebuilder:validation:MinLength=1
	Run string `json:"run"`
	// +kubebuilder:validation:MinLength=1
	Step string `json:"step"`
	// Depth counts the runs above this one, to stop runbooks that call each
	// other forever.
	// +kubebuilder:validation:Minimum=1
	Depth int32 `json:"depth"`
}

// StepPhase is where a step is.
// +kubebuilder:validation:Enum=Pending;Running;Succeeded;Failed;Skipped
type StepPhase string

const (
	StepPending   StepPhase = "Pending"
	StepRunning   StepPhase = "Running"
	StepSucceeded StepPhase = "Succeeded"
	StepFailed    StepPhase = "Failed"
	StepSkipped   StepPhase = "Skipped"
)

// Finished reports whether the step is over.
func (p StepPhase) Finished() bool {
	return p == StepSucceeded || p == StepFailed || p == StepSkipped
}

// StepStatus is how one step went.
type StepStatus struct {
	Name string `json:"name"`

	// +optional
	Phase StepPhase `json:"phase,omitempty"`

	// +optional
	Reason string `json:"reason,omitempty"`

	// +optional
	Message string `json:"message,omitempty"`

	// JobName runs a script or command step.
	// +optional
	JobName string `json:"jobName,omitempty"`

	// PodName is the pod of the last attempt, where the logs are.
	// +optional
	PodName string `json:"podName,omitempty"`

	// RunName is the run a step that runs another runbook started.
	// +optional
	RunName string `json:"runName,omitempty"`

	// +optional
	ExitCode *int32 `json:"exitCode,omitempty"`

	// Attempts made, retries included.
	// +optional
	Attempts int32 `json:"attempts,omitempty"`

	// +optional
	StartTime *metav1.Time `json:"startTime,omitempty"`

	// +optional
	CompletionTime *metav1.Time `json:"completionTime,omitempty"`

	// Outputs the step wrote to $TF_OUTPUTS.
	// +optional
	Outputs map[string]string `json:"outputs,omitempty"`
}

// Decision approves or rejects a run.
type Decision struct {
	// Approved is true to let the run start, false to reject it.
	Approved bool `json:"approved"`

	// By is who decided.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	By string `json:"by"`

	// At is when.
	At metav1.Time `json:"at"`

	// Comment explains the decision.
	// +optional
	// +kubebuilder:validation:MaxLength=1000
	Comment string `json:"comment,omitempty"`
}

// CancelRequest asks to stop a run.
type CancelRequest struct {
	// By is who cancelled it.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	By string `json:"by"`

	// At is when.
	At metav1.Time `json:"at"`
}

// RunStatus defines the observed state of Run.
type RunStatus struct {
	// Phase of the run.
	// +optional
	Phase RunPhase `json:"phase,omitempty"`

	// Reason is a short, machine-readable cause when the run failed.
	// +optional
	Reason string `json:"reason,omitempty"`

	// Message explains the phase to people.
	// +optional
	Message string `json:"message,omitempty"`

	// JobName is the Job that runs it.
	// +optional
	JobName string `json:"jobName,omitempty"`

	// PodName is the pod that ran it, where its logs are.
	// +optional
	PodName string `json:"podName,omitempty"`

	// ExitCode of the script or command, once it ended.
	// +optional
	ExitCode *int32 `json:"exitCode,omitempty"`

	// StartTime is when the pod started running.
	// +optional
	StartTime *metav1.Time `json:"startTime,omitempty"`

	// CompletionTime is when the run finished.
	// +optional
	CompletionTime *metav1.Time `json:"completionTime,omitempty"`

	// Steps is how each step went, in order.
	// +optional
	// +listType=map
	// +listMapKey=name
	Steps []StepStatus `json:"steps,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Runbook",type=string,JSONPath=`.spec.runbookRef`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Reason",type=string,JSONPath=`.status.reason`
// +kubebuilder:printcolumn:name="By",type=string,JSONPath=`.spec.requestedBy`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// Run is one execution of a Runbook.
type Run struct {
	metav1.TypeMeta `json:",inline"`

	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// +required
	Spec RunSpec `json:"spec"`

	// +optional
	Status RunStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// RunList contains a list of Run.
type RunList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Run `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(scheme *runtime.Scheme) error {
		scheme.AddKnownTypes(SchemeGroupVersion, &Run{}, &RunList{})
		return nil
	})
}
