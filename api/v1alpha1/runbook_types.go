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

// ParamType is the type of a runbook parameter. It decides how the value is
// validated and which form field the UI shows.
// +kubebuilder:validation:Enum=string;number;boolean;choice
type ParamType string

const (
	ParamString  ParamType = "string"
	ParamNumber  ParamType = "number"
	ParamBoolean ParamType = "boolean"
	ParamChoice  ParamType = "choice"
)

// Param declares one input of a runbook. Values reach the container as the
// environment variable TF_PARAM_<NAME>, with the name upper-cased and dashes
// turned into underscores.
type Param struct {
	// Name of the parameter: lower case letters, digits and dashes.
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9-]{0,62}$`
	Name string `json:"name"`

	// Type of the value.
	// +kubebuilder:default=string
	// +optional
	Type ParamType `json:"type,omitempty"`

	// Description shown next to the form field.
	// +optional
	Description string `json:"description,omitempty"`

	// Required parameters must have a value, given by the run or by Default.
	// +optional
	Required bool `json:"required,omitempty"`

	// Default value used when the run does not set one.
	// +optional
	Default string `json:"default,omitempty"`

	// Choices lists the accepted values when Type is choice.
	// +optional
	Choices []string `json:"choices,omitempty"`

	// Pattern is a regular expression a string value must match.
	// +optional
	Pattern string `json:"pattern,omitempty"`
}

// RunbookSpec defines what a runbook runs and which inputs it takes.
// Set Script to run a shell script in the runner image, or Command to run a
// command of your own image. One of the two is required.
// +kubebuilder:validation:XValidation:rule="has(self.script) != has(self.command)",message="set either script or command"
type RunbookSpec struct {
	// Description of what the runbook does.
	// +optional
	Description string `json:"description,omitempty"`

	// Folder places the runbook in the catalog, such as "database/backups".
	// Slashes nest folders. It only organizes the UI: permissions come from
	// the namespace, which the UI shows as the project.
	// +optional
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9][A-Za-z0-9 ._-]*(/[A-Za-z0-9][A-Za-z0-9 ._-]*)*$`
	Folder string `json:"folder,omitempty"`

	// Tags group runbooks in the catalog.
	// +optional
	Tags []string `json:"tags,omitempty"`

	// Params are the inputs a run can set.
	// +listType=map
	// +listMapKey=name
	// +optional
	Params []Param `json:"params,omitempty"`

	// Script is a shell script run with `sh -ec` in Image, or in the runner
	// image when Image is empty.
	// +optional
	Script *string `json:"script,omitempty"`

	// Command and its arguments, run in Image.
	// +optional
	Command []string `json:"command,omitempty"`

	// Image runs the script or command. Defaults to the runner image the
	// controller is configured with.
	// +optional
	Image string `json:"image,omitempty"`

	// ServiceAccountName the run's pod uses. Give each runbook its own
	// account with only the permissions it needs.
	// +optional
	ServiceAccountName string `json:"serviceAccountName,omitempty"`

	// TimeoutSeconds stops a run that takes longer.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=600
	// +optional
	TimeoutSeconds int64 `json:"timeoutSeconds,omitempty"`

	// HistoryLimit is how many finished runs of this runbook are kept.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=20
	// +optional
	HistoryLimit int32 `json:"historyLimit,omitempty"`

	// Approval, when required, holds each run until someone approves it.
	// +optional
	Approval *ApprovalPolicy `json:"approval,omitempty"`

	// Notify sends a message to a channel when runs reach some states.
	// Channels are defined in the taskfleets config, so no URL or token is
	// stored here.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=10
	Notify []Notification `json:"notify,omitempty"`
}

// ApprovalPolicy says who must approve runs before they start.
type ApprovalPolicy struct {
	// Required holds every run until it is approved or rejected.
	Required bool `json:"required"`

	// Approvers are the users who may decide, besides admins. Nobody can
	// approve a run they asked for.
	// +optional
	// +listType=set
	Approvers []string `json:"approvers,omitempty"`
}

// NotifyEvent is a moment worth telling people about.
// +kubebuilder:validation:Enum=AwaitingApproval;Succeeded;Failed
type NotifyEvent string

const (
	NotifyAwaitingApproval NotifyEvent = "AwaitingApproval"
	NotifySucceeded        NotifyEvent = "Succeeded"
	NotifyFailed           NotifyEvent = "Failed"
)

// Notification sends some events of this runbook's runs to a channel.
type Notification struct {
	// Channel is the name of a channel in the taskfleets config.
	// +kubebuilder:validation:MinLength=1
	Channel string `json:"channel"`

	// On lists the events to send.
	// +kubebuilder:validation:MinItems=1
	// +listType=set
	On []NotifyEvent `json:"on"`
}

// RunbookStatus defines the observed state of Runbook.
type RunbookStatus struct {
	// LastRunName is the most recent run of this runbook.
	// +optional
	LastRunName string `json:"lastRunName,omitempty"`

	// LastRunPhase is the phase of the most recent run.
	// +optional
	LastRunPhase RunPhase `json:"lastRunPhase,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:validation:XValidation:rule="self.metadata.name.size() <= 63",message="runbook names are at most 63 characters"
// +kubebuilder:resource:shortName=rb
// +kubebuilder:printcolumn:name="Description",type=string,JSONPath=`.spec.description`
// +kubebuilder:printcolumn:name="Last run",type=string,JSONPath=`.status.lastRunPhase`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// Runbook is an operational task people can run on demand, with typed
// parameters, in its own pod.
type Runbook struct {
	metav1.TypeMeta `json:",inline"`

	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// +required
	Spec RunbookSpec `json:"spec"`

	// +optional
	Status RunbookStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// RunbookList contains a list of Runbook.
type RunbookList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Runbook `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(scheme *runtime.Scheme) error {
		scheme.AddKnownTypes(SchemeGroupVersion, &Runbook{}, &RunbookList{})
		return nil
	})
}
