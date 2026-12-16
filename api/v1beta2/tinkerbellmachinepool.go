/*
Copyright 2026 The Tinkerbell Authors.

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
	// MachinePoolFinalizer lets the TinkerbellMachinePool controller remove the pool's
	// TinkerbellMachines, through their Machines, before the pool goes away.
	MachinePoolFinalizer = "infrastructure.cluster.x-k8s.io/tinkerbellmachinepool"

	// PoolInstallerImageAnnotation is set on a TinkerbellMachine a TinkerbellMachinePool creates
	// and records the installer image its bootstrap data named when the machine was created, from
	// the bootstrap data Secret's InstallerImageAnnotation. A member whose recorded image differs
	// from the Secret's current one is re-imaged.
	PoolInstallerImageAnnotation = "infrastructure.cluster.x-k8s.io/pool-installer-image"

	// InstallerImageAnnotation is the annotation a bootstrap provider may set on a bootstrap
	// data Secret to name the installer image the configuration installs. CABPT sets it when the
	// image is resolved from spec.imageFactory.
	InstallerImageAnnotation = "bootstrap.cluster.x-k8s.io/installer-image"
)

// TinkerbellMachinePool condition types and reasons.
const (
	// ReplicasReadyCondition reports whether every replica the MachinePool asks for is
	// provisioned from the pool's current configuration.
	ReplicasReadyCondition = "ReplicasReady"

	// ReplicasReadyReason means every replica is provisioned and up to date.
	ReplicasReadyReason = "ReplicasReady"

	// ReplicasNotReadyReason means replicas are missing, still provisioning, being deleted or
	// outdated; the condition message gives the counts.
	ReplicasNotReadyReason = "ReplicasNotReady"

	// WaitingForBootstrapDataReason means the MachinePool has no bootstrap data yet, so no
	// replica is created.
	WaitingForBootstrapDataReason = "WaitingForBootstrapData"
)

// TinkerbellMachinePoolSpec defines the desired state of TinkerbellMachinePool.
type TinkerbellMachinePoolSpec struct {
	// TinkerbellMachineConfig is how each replica is provisioned. It is copied into the
	// TinkerbellMachine the pool creates for the replica. A replica whose copy differs from the
	// pool's current configuration is replaced, one at a time.
	TinkerbellMachineConfig `json:",inline"`

	// ProviderID identifies the pool. It is informational: it names no infrastructure.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	ProviderID string `json:"providerID,omitempty"`

	// ProviderIDList is the provider IDs of the pool's replicas, set by the controller from the
	// TinkerbellMachines it created.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=10000
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=512
	ProviderIDList []string `json:"providerIDList,omitempty"`
}

// TinkerbellMachinePoolStatus defines the observed state of TinkerbellMachinePool.
type TinkerbellMachinePoolStatus struct {
	// Initialization provides observations of the TinkerbellMachinePool initialization process.
	// NOTE: Fields in this struct are part of the Cluster API contract.
	// +optional
	Initialization *TinkerbellMachinePoolInitializationStatus `json:"initialization,omitempty"`

	// Ready mirrors initialization.provisioned for Cluster API before v1.15, whose MachinePool
	// controller reads only this field. Cluster API v1.15 reads initialization.provisioned, and
	// falls back to this field only when that is not set. It goes once the releases that need it
	// are no longer supported.
	// +optional
	Ready bool `json:"ready,omitempty"`

	// Replicas is the number of TinkerbellMachines the pool has, including ones being deleted.
	// +optional
	Replicas int32 `json:"replicas"`

	// ReadyReplicas is the number of the pool's TinkerbellMachines that are provisioned and not
	// being deleted.
	// +optional
	ReadyReplicas int32 `json:"readyReplicas,omitempty"`

	// UpToDateReplicas is the number of the pool's TinkerbellMachines, not being deleted, that
	// were created from the pool's current configuration.
	// +optional
	UpToDateReplicas int32 `json:"upToDateReplicas,omitempty"`

	// InfrastructureMachineKind is the kind of the machines behind the pool's replicas,
	// TinkerbellMachine. Its presence opts the pool into Cluster API MachinePool Machines.
	// +optional
	InfrastructureMachineKind string `json:"infrastructureMachineKind,omitempty"`

	// Conditions defines current service state of the TinkerbellMachinePool.
	// +optional
	// +listType=map
	// +listMapKey=type
	// +kubebuilder:validation:MaxItems=32
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// TinkerbellMachinePoolInitializationStatus provides observations of the TinkerbellMachinePool
// initialization process.
// +kubebuilder:validation:MinProperties=1
type TinkerbellMachinePoolInitializationStatus struct {
	// provisioned is true once the pool has been reconciled with bootstrap data available. A
	// pool has no infrastructure of its own, so it does not wait for its replicas.
	// NOTE: this field is part of the Cluster API contract.
	// +optional
	Provisioned *bool `json:"provisioned,omitempty"`
}

// GetConditions returns the conditions for the TinkerbellMachinePool.
func (p *TinkerbellMachinePool) GetConditions() []metav1.Condition {
	return p.Status.Conditions
}

// SetConditions sets the conditions on the TinkerbellMachinePool.
func (p *TinkerbellMachinePool) SetConditions(conditions []metav1.Condition) {
	p.Status.Conditions = conditions
}

// +kubebuilder:subresource:status
// +kubebuilder:object:root=true
// +kubebuilder:resource:path=tinkerbellmachinepools,scope=Namespaced,categories=cluster-api
// +kubebuilder:storageversion
// +kubebuilder:printcolumn:name="Cluster",type="string",JSONPath=".metadata.labels.cluster\\.x-k8s\\.io/cluster-name",description="Cluster to which this TinkerbellMachinePool belongs"
// +kubebuilder:printcolumn:name="Replicas",type="integer",JSONPath=".status.replicas",description="TinkerbellMachines in the pool"
// +kubebuilder:printcolumn:name="Ready",type="integer",JSONPath=".status.readyReplicas",description="Provisioned TinkerbellMachines"
// +kubebuilder:printcolumn:name="UpToDate",type="integer",JSONPath=".status.upToDateReplicas",description="TinkerbellMachines created from the current configuration"
// +kubebuilder:printcolumn:name="MachinePool",type="string",JSONPath=".metadata.ownerReferences[?(@.kind==\"MachinePool\")].name",description="MachinePool which owns this TinkerbellMachinePool"

// TinkerbellMachinePool is the Schema for the tinkerbellmachinepools API. It backs a Cluster API
// MachinePool with one TinkerbellMachine per replica.
type TinkerbellMachinePool struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   TinkerbellMachinePoolSpec   `json:"spec,omitempty"`
	Status TinkerbellMachinePoolStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// TinkerbellMachinePoolList contains a list of TinkerbellMachinePool.
type TinkerbellMachinePoolList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []TinkerbellMachinePool `json:"items"`
}
