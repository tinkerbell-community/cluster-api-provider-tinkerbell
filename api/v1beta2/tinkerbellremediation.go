/*
Copyright The Tinkerbell Authors.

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

package v1beta2

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// RemediationFinalizer lets the remediation controller remove the out-of-service taint it
	// put on a Node before the TinkerbellRemediation goes away.
	RemediationFinalizer = "infrastructure.cluster.x-k8s.io/tinkerbellremediation"

	// RemediationTypeReboot power cycles the machine through its BMC.
	RemediationTypeReboot = "Reboot"

	// RemediationPhaseRunning means a power cycle is in progress.
	RemediationPhaseRunning = "Running"

	// RemediationPhaseWaiting means the machine was powered on again and the remediation is
	// waiting for the MachineHealthCheck to find it healthy.
	RemediationPhaseWaiting = "Waiting"

	// RemediationPhaseEscalated means power cycling did not help, or could not be done, and the
	// Machine was handed back to its owner, which replaces it.
	RemediationPhaseEscalated = "Escalated"
)

// TinkerbellRemediationSpec defines how an unhealthy machine is remediated.
type TinkerbellRemediationSpec struct {
	// Strategy is how the machine is remediated.
	// +optional
	Strategy RemediationStrategy `json:"strategy,omitempty,omitzero"`
}

// RemediationStrategy is how a machine is remediated, and how hard to try.
type RemediationStrategy struct {
	// Type is the remediation. Reboot, the only one, hard power cycles the machine through its
	// BMC.
	// +optional
	// +kubebuilder:default=Reboot
	// +kubebuilder:validation:Enum=Reboot
	Type string `json:"type,omitempty"`

	// RetryLimit is how many power cycles are tried before the machine is handed back to its
	// owner to be replaced.
	// +optional
	// +kubebuilder:default=1
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=10
	RetryLimit int32 `json:"retryLimit,omitempty"`

	// TimeoutSeconds is how long to wait after a power cycle for the MachineHealthCheck to find
	// the machine healthy again.
	// +optional
	// +kubebuilder:default=600
	// +kubebuilder:validation:Minimum=120
	TimeoutSeconds int32 `json:"timeoutSeconds,omitempty"`
}

// TinkerbellRemediationStatus is what the remediation has done so far.
type TinkerbellRemediationStatus struct {
	// Phase is Running while a power cycle is in progress, Waiting while the machine has been
	// powered on again and may recover, and Escalated once the Machine was handed to its owner.
	// +optional
	// +kubebuilder:validation:Enum=Running;Waiting;Escalated
	Phase string `json:"phase,omitempty"`

	// RetryCount is how many power cycles have completed without the machine recovering.
	// +optional
	RetryCount int32 `json:"retryCount,omitempty"`

	// LastRemediated is when the machine was last powered on again.
	// +optional
	LastRemediated *metav1.Time `json:"lastRemediated,omitempty"`

	// OutOfServiceTaintAdded records that the remediation put the
	// node.kubernetes.io/out-of-service taint on the Node, so that it removes it again.
	// +optional
	OutOfServiceTaintAdded bool `json:"outOfServiceTaintAdded,omitempty"`

	// Message describes the current step, or why the Machine was escalated.
	// +optional
	Message string `json:"message,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=tinkerbellremediations,scope=Namespaced,categories=cluster-api
// +kubebuilder:storageversion
// +kubebuilder:printcolumn:name="Phase",type="string",JSONPath=".status.phase",description="Remediation phase"
// +kubebuilder:printcolumn:name="Retries",type="integer",JSONPath=".status.retryCount",description="Power cycles done"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"

// TinkerbellRemediation is a request to remediate an unhealthy machine by power cycling it
// through its BMC. A MachineHealthCheck whose spec.remediation.templateRef names a
// TinkerbellRemediationTemplate creates one, named after the unhealthy Machine, and deletes it
// once the Machine is healthy again.
type TinkerbellRemediation struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   TinkerbellRemediationSpec   `json:"spec,omitempty"`
	Status TinkerbellRemediationStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// TinkerbellRemediationList contains a list of TinkerbellRemediation.
type TinkerbellRemediationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []TinkerbellRemediation `json:"items"`
}

// TinkerbellRemediationTemplateSpec is the template a MachineHealthCheck creates
// TinkerbellRemediations from.
type TinkerbellRemediationTemplateSpec struct {
	Template TinkerbellRemediationTemplateResource `json:"template"`
}

// TinkerbellRemediationTemplateResource describes the TinkerbellRemediation created from the
// template.
type TinkerbellRemediationTemplateResource struct {
	// Spec is the remediation's specification.
	Spec TinkerbellRemediationSpec `json:"spec"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:path=tinkerbellremediationtemplates,scope=Namespaced,categories=cluster-api
// +kubebuilder:storageversion

// TinkerbellRemediationTemplate is the template a MachineHealthCheck's
// spec.remediation.templateRef names to have unhealthy machines power cycled before they are
// replaced.
type TinkerbellRemediationTemplate struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec TinkerbellRemediationTemplateSpec `json:"spec,omitempty"`
}

// +kubebuilder:object:root=true

// TinkerbellRemediationTemplateList contains a list of TinkerbellRemediationTemplate.
type TinkerbellRemediationTemplateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []TinkerbellRemediationTemplate `json:"items"`
}
