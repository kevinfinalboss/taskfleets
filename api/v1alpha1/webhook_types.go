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

// WebhookParam sets one param of the runs a webhook starts: to a fixed
// value, or to a value read from the request body with a JSONPath.
// +kubebuilder:validation:XValidation:rule="has(self.value) != has(self.from)",message="set either value or from"
type WebhookParam struct {
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9-]{0,62}$`
	Name string `json:"name"`

	// Value is a fixed value.
	// +optional
	Value *string `json:"value,omitempty"`

	// From is a JSONPath into the body, or into each item with ForEach,
	// such as {.labels.namespace}.
	// +optional
	// +kubebuilder:validation:MaxLength=256
	From string `json:"from,omitempty"`
}

// WebhookConcurrency says what to do when the same call comes again while
// its run is still going.
// +kubebuilder:validation:Enum=Allow;Forbid
type WebhookConcurrency string

const (
	WebhookAllow  WebhookConcurrency = "Allow"
	WebhookForbid WebhookConcurrency = "Forbid"
)

// WebhookSpec defines which runbook a webhook runs and with what.
type WebhookSpec struct {
	// RunbookRef is the runbook to run, in the same namespace.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	RunbookRef string `json:"runbookRef"`

	// Params of the runs. They are checked like any other run's, so a
	// caller can only send values the runbook accepts. Secret params cannot
	// come from a webhook.
	// +optional
	// +listType=map
	// +listMapKey=name
	Params []WebhookParam `json:"params,omitempty"`

	// ForEach is a JSONPath to a list in the body, such as {.alerts[*]} for
	// Alertmanager. Each item starts a run, up to ten per call, and From
	// paths read from the item.
	// +optional
	// +kubebuilder:validation:MaxLength=256
	ForEach string `json:"forEach,omitempty"`

	// TokenHash is the SHA-256 of the token callers send, as
	// sha256:<hex>. The UI makes tokens, and `taskfleets hash-token` hashes
	// one, so only the hash is stored, in the cluster or in Git.
	// +optional
	// +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
	TokenHash string `json:"tokenHash,omitempty"`

	// ConcurrencyPolicy Forbid, the default, skips a call while a run it
	// started with the same params is still going, so repeated alerts do
	// not pile up runs.
	// +optional
	// +kubebuilder:default=Forbid
	ConcurrencyPolicy WebhookConcurrency `json:"concurrencyPolicy,omitempty"`

	// Suspend refuses calls without deleting the webhook.
	// +optional
	Suspend bool `json:"suspend,omitempty"`
}

// WebhookStatus is what the webhook did last.
type WebhookStatus struct {
	// +optional
	LastCallTime *metav1.Time `json:"lastCallTime,omitempty"`

	// +optional
	LastRunName string `json:"lastRunName,omitempty"`

	// Message explains the last call that started nothing.
	// +optional
	Message string `json:"message,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=hook
// +kubebuilder:printcolumn:name="Runbook",type=string,JSONPath=`.spec.runbookRef`
// +kubebuilder:printcolumn:name="Suspended",type=boolean,JSONPath=`.spec.suspend`
// +kubebuilder:printcolumn:name="Last run",type=string,JSONPath=`.status.lastRunName`
// +kubebuilder:printcolumn:name="Called",type=date,JSONPath=`.status.lastCallTime`

// Webhook starts runs of a runbook when something calls its URL, such as
// Alertmanager or a CI job.
type Webhook struct {
	metav1.TypeMeta `json:",inline"`

	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// +required
	Spec WebhookSpec `json:"spec"`

	// +optional
	Status WebhookStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// WebhookList contains a list of Webhook.
type WebhookList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Webhook `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(scheme *runtime.Scheme) error {
		scheme.AddKnownTypes(SchemeGroupVersion, &Webhook{}, &WebhookList{})
		return nil
	})
}
