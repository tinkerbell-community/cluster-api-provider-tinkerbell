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
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
)

// TinkerbellMachinePoolTemplateSpec defines the desired state of TinkerbellMachinePoolTemplate.
type TinkerbellMachinePoolTemplateSpec struct {
	Template TinkerbellMachinePoolTemplateResource `json:"template"`
}

// TinkerbellMachinePoolTemplateResource describes the TinkerbellMachinePool stamped out from the
// template.
//
// Its spec is the TinkerbellMachineConfig alone: ProviderID and ProviderIDList are set by the
// controller and have no place in a template.
type TinkerbellMachinePoolTemplateResource struct {
	// Standard object's metadata applied to TinkerbellMachinePools created from this template.
	// +optional
	ObjectMeta clusterv1.ObjectMeta `json:"metadata,omitempty,omitzero"`

	// Spec is how each replica of a pool created from the template is provisioned.
	Spec TinkerbellMachineConfig `json:"spec"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:path=tinkerbellmachinepooltemplates,scope=Namespaced,categories=cluster-api
// +kubebuilder:storageversion

// TinkerbellMachinePoolTemplate is the Schema for the tinkerbellmachinepooltemplates API. The
// Cluster API topology controller stamps TinkerbellMachinePools out of it for the MachinePools of
// ClusterClass-based clusters; CAPT itself does not reconcile it.
type TinkerbellMachinePoolTemplate struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec TinkerbellMachinePoolTemplateSpec `json:"spec,omitempty"`
}

// +kubebuilder:object:root=true

// TinkerbellMachinePoolTemplateList contains a list of TinkerbellMachinePoolTemplate.
type TinkerbellMachinePoolTemplateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []TinkerbellMachinePoolTemplate `json:"items"`
}
