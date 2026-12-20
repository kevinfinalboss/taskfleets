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
// +kubebuilder:validation:Enum=string;number;boolean;choice;secret
type ParamType string

const (
	ParamString  ParamType = "string"
	ParamNumber  ParamType = "number"
	ParamBoolean ParamType = "boolean"
	ParamChoice  ParamType = "choice"
	// ParamSecret values are kept in a Secret owned by the run, never in the
	// Run itself, and are hidden in the logs.
	ParamSecret ParamType = "secret"
)

// Param declares one input of a runbook. Values reach the container as the
// environment variable TF_PARAM_<NAME>, with the name upper-cased and dashes
// turned into underscores.
// +kubebuilder:validation:XValidation:rule="!has(self.type) || self.type != 'secret' || !has(self.default)",message="secret params cannot have a default"
// +kubebuilder:validation:XValidation:rule="!has(self.choicesFrom) || (has(self.type) && self.type == 'choice')",message="choicesFrom is for choice params"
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

	// ChoicesFrom fills the choices when the form opens, instead of a fixed
	// list.
	// +optional
	ChoicesFrom *ChoicesFrom `json:"choicesFrom,omitempty"`

	// Pattern is a regular expression a string value must match.
	// +optional
	Pattern string `json:"pattern,omitempty"`
}

// ChoicesFrom says where the choices of a param come from.
type ChoicesFrom struct {
	// Kubernetes lists the names of objects in the cluster, as the
	// runbook's service account sees them: a runbook can only offer what it
	// may touch.
	Kubernetes *KubernetesChoices `json:"kubernetes"`
}

// KubernetesChoices lists objects of one resource.
type KubernetesChoices struct {
	// APIVersion of the resource, such as v1 or apps/v1.
	// +kubebuilder:default=v1
	// +optional
	APIVersion string `json:"apiVersion,omitempty"`

	// Resource is the plural name, such as deployments.
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9]*$`
	Resource string `json:"resource"`

	// Namespace to list in. It can use $(params.<name>), so one param
	// picks the namespace and another the object in it. Empty lists
	// cluster-scoped objects, such as namespaces.
	// +optional
	// +kubebuilder:validation:MaxLength=253
	Namespace string `json:"namespace,omitempty"`

	// LabelSelector narrows the list, such as app.kubernetes.io/part-of=media.
	// +optional
	// +kubebuilder:validation:MaxLength=512
	LabelSelector string `json:"labelSelector,omitempty"`
}

// RunConcurrencyPolicy says what happens to a run while another one of the
// same runbook is going.
// +kubebuilder:validation:Enum=Allow;Forbid;Queue
type RunConcurrencyPolicy string

const (
	// RunsAllow runs them side by side.
	RunsAllow RunConcurrencyPolicy = "Allow"
	// RunsForbid fails the new run at once.
	RunsForbid RunConcurrencyPolicy = "Forbid"
	// RunsQueue holds the new run until the others end, oldest first.
	RunsQueue RunConcurrencyPolicy = "Queue"
)

// Concurrency limits runs of a runbook to one at a time.
type Concurrency struct {
	// Policy for a run while another is going.
	Policy RunConcurrencyPolicy `json:"policy"`

	// KeyParams limits the rule to runs with the same values of these
	// params, such as the database a restore writes to. Empty means every
	// run of the runbook.
	// +optional
	// +listType=set
	KeyParams []string `json:"keyParams,omitempty"`
}

// EnvVar is an environment variable of a runbook's steps, set to a value or
// read from a key of a Secret in the runbook's namespace. Values read from a
// Secret are hidden in the logs.
// +kubebuilder:validation:XValidation:rule="has(self.value) != has(self.secret)",message="set either value or secret"
type EnvVar struct {
	// Name of the variable. Names starting with TF_ are taskfleets' own.
	// +kubebuilder:validation:Pattern=`^[A-Za-z_][A-Za-z0-9_]*$`
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:XValidation:rule="!self.startsWith('TF_')",message="names starting with TF_ are reserved"
	Name string `json:"name"`

	// Value of the variable.
	// +optional
	Value *string `json:"value,omitempty"`

	// Secret reads the value from a Secret.
	// +optional
	Secret *SecretKey `json:"secret,omitempty"`
}

// SecretKey is one key of a Secret in the same namespace.
type SecretKey struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// +kubebuilder:validation:MinLength=1
	Key string `json:"key"`
}

// StepWhen decides whether a step runs, given how the steps before it went.
// +kubebuilder:validation:Enum=OnSuccess;OnFailure;Always
type StepWhen string

const (
	// WhenOnSuccess runs the step if no step before it failed.
	WhenOnSuccess StepWhen = "OnSuccess"
	// WhenOnFailure runs the step only if a step before it failed: cleanup,
	// rollback or a notification.
	WhenOnFailure StepWhen = "OnFailure"
	// WhenAlways runs the step either way.
	WhenAlways StepWhen = "Always"
)

// Step is one part of a runbook. Each step runs in a pod of its own, after
// the one before it ends, and has its own logs.
// +kubebuilder:validation:XValidation:rule="[has(self.script), has(self.command), has(self.runbook)].filter(x, x).size() == 1",message="set one of script, command or runbook"
// +kubebuilder:validation:XValidation:rule="!has(self.params) || has(self.runbook)",message="params are for steps that run another runbook"
// +kubebuilder:validation:XValidation:rule="!has(self.runbook) || (!has(self.image) && !has(self.env) && !has(self.serviceAccountName) && !has(self.retries))",message="a step that runs another runbook takes only params, when and continueOnError"
type Step struct {
	// Name of the step, unique in the runbook.
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9-]{0,39}$`
	Name string `json:"name"`

	// Script is a shell script run with `sh -ec`.
	// +optional
	Script *string `json:"script,omitempty"`

	// Command and its arguments.
	// +optional
	Command []string `json:"command,omitempty"`

	// Runbook runs another runbook of the same namespace as this step, as a
	// run of its own that follows that runbook's rules, approval included.
	// +optional
	// +kubebuilder:validation:MaxLength=63
	Runbook string `json:"runbook,omitempty"`

	// Params of the other runbook. Values can use $(params.<name>) and
	// $(steps.<step>.outputs.<key>).
	// +optional
	Params map[string]string `json:"params,omitempty"`

	// Image runs the step; defaults to the runbook's image.
	// +optional
	Image string `json:"image,omitempty"`

	// ServiceAccountName of the step's pod; defaults to the runbook's.
	// +optional
	ServiceAccountName string `json:"serviceAccountName,omitempty"`

	// Env adds variables to this step only.
	// +optional
	// +listType=map
	// +listMapKey=name
	Env []EnvVar `json:"env,omitempty"`

	// TimeoutSeconds stops the step, retries included; defaults to the
	// runbook's timeout.
	// +optional
	// +kubebuilder:validation:Minimum=1
	TimeoutSeconds int64 `json:"timeoutSeconds,omitempty"`

	// Retries runs a failed step again, up to this many times, waiting 10s,
	// 20s, 40s and so on between attempts.
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=10
	Retries int32 `json:"retries,omitempty"`

	// When decides whether the step runs. Defaults to OnSuccess.
	// +optional
	When StepWhen `json:"when,omitempty"`

	// ContinueOnError lets the steps after this one run as if it had
	// succeeded, and does not fail the run.
	// +optional
	ContinueOnError bool `json:"continueOnError,omitempty"`
}

// RunbookSpec defines what a runbook runs and which inputs it takes.
// Set Script to run a shell script in the runner image, Command to run a
// command of your own image, or Steps for several of them in order.
// +kubebuilder:validation:XValidation:rule="[has(self.script), has(self.command), has(self.steps)].filter(x, x).size() == 1",message="set one of script, command or steps"
// +kubebuilder:validation:XValidation:rule="!has(self.steps) || !has(self.retries)",message="with steps, set retries on each step"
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

	// Steps run one after the other, each in its own pod.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=20
	Steps []Step `json:"steps,omitempty"`

	// Env sets variables for every step.
	// +optional
	// +listType=map
	// +listMapKey=name
	Env []EnvVar `json:"env,omitempty"`

	// Retries runs a failed script or command again, up to this many times.
	// With steps, set retries on each step.
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=10
	Retries int32 `json:"retries,omitempty"`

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

	// Concurrency allows one run at a time, of the runbook or of each set
	// of values of some params. Without it runs go side by side.
	// +optional
	Concurrency *Concurrency `json:"concurrency,omitempty"`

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
