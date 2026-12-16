/*
Copyright 2022 The Tinkerbell Authors.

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
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// TinkerbellMachineTemplateSpec defines the desired state of TinkerbellMachineTemplate.
type TinkerbellMachineTemplateSpec struct {
	Template TinkerbellMachineTemplateResource `json:"template"`
}

// TinkerbellMachineTemplateStatus defines the observed state of TinkerbellMachineTemplate.
type TinkerbellMachineTemplateStatus struct {
	// Capacity is what a machine created from this template offers at least: the smallest CPU
	// count and memory size among the Hardware the template can select, as far as Tinkerbell
	// has an inventory of it. The cluster autoscaler reads it to scale a node group up from zero:
	// https://github.com/kubernetes-sigs/cluster-api/blob/main/docs/proposals/20210310-opt-in-autoscaling-from-zero.md
	// NOTE: this field is part of the Cluster API contract.
	// +optional
	Capacity corev1.ResourceList `json:"capacity,omitempty"`

	// NodeInfo is the architecture and operating system of a Node created from this template.
	// NOTE: this field is part of the Cluster API contract.
	// +optional
	NodeInfo NodeInfo `json:"nodeInfo,omitempty,omitzero"`
}

// Architecture is the CPU architecture of a Node.
// +kubebuilder:validation:Enum=amd64;arm64;s390x;ppc64le
type Architecture string

const (
	// ArchitectureAmd64 is the amd64 (x86_64) architecture.
	ArchitectureAmd64 Architecture = "amd64"
	// ArchitectureArm64 is the arm64 (aarch64) architecture.
	ArchitectureArm64 Architecture = "arm64"
	// ArchitectureS390x is the s390x architecture.
	ArchitectureS390x Architecture = "s390x"
	// ArchitecturePpc64le is the ppc64le architecture.
	ArchitecturePpc64le Architecture = "ppc64le"
)

// NodeInfo is the architecture and operating system of a Node.
// +kubebuilder:validation:MinProperties=1
type NodeInfo struct {
	// Architecture is the CPU architecture of the Node. It is unset when the Hardware the
	// template can select is not all of one architecture.
	// +optional
	Architecture Architecture `json:"architecture,omitempty"`

	// OperatingSystem is the operating system of the Node, such as linux.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	OperatingSystem string `json:"operatingSystem,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=tinkerbellmachinetemplates,scope=Namespaced,categories=cluster-api
// +kubebuilder:storageversion

// TinkerbellMachineTemplate is the Schema for the tinkerbellmachinetemplates API.
type TinkerbellMachineTemplate struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   TinkerbellMachineTemplateSpec   `json:"spec,omitempty"`
	Status TinkerbellMachineTemplateStatus `json:"status,omitempty,omitzero"`
}

// +kubebuilder:object:root=true

// TinkerbellMachineTemplateList contains a list of TinkerbellMachineTemplate.
type TinkerbellMachineTemplateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []TinkerbellMachineTemplate `json:"items"`
}
