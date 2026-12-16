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
	tinkv1 "github.com/tinkerbell/tinkerbell/api/v1alpha1/tinkerbell"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ipamv1 "sigs.k8s.io/cluster-api/api/ipam/v1beta2"
)

const (
	// MachineFinalizer allows ReconcileTinkerbellMachine to clean up Tinkerbell resources before
	// removing it from the apiserver.
	MachineFinalizer = "infrastructure.cluster.x-k8s.io/tinkerbellmachine"

	// MachineLegacyFinalizer is the old finalizer name without a path separator.
	// Kept for backward-compatible removal during upgrades.
	MachineLegacyFinalizer = "tinkerbellmachine.infrastructure.cluster.x-k8s.io"

	// IPAddressClaimFinalizer is placed on the IPAddressClaim CAPT creates for a machine. A
	// claim deleted out from under a running machine then lingers and is reported, instead of
	// being silently replaced by a fresh allocation that could change the node's address.
	IPAddressClaimFinalizer = "infrastructure.cluster.x-k8s.io/ipaddressclaim"
)

// TinkerbellMachineConfig contains user-configurable fields that define how a machine
// should be provisioned. These fields are safe to set in a TinkerbellMachineTemplate
// and will be copied into each TinkerbellMachine created from the template.
//
// +kubebuilder:validation:XValidation:rule="[has(self.tasks), has(self.templateInline), has(self.templateRef)].filter(x, x).size() <= 1",message="at most one of tasks, templateInline and templateRef may be set"
// +kubebuilder:validation:XValidation:rule="!(has(self.references) || has(self.vars)) || !(has(self.templateInline) || has(self.templateRef))",message="references and vars apply to tasks and cannot be set with templateInline or templateRef"
type TinkerbellMachineConfig struct {
	// Tasks are the Tinkerbell v1alpha2 Tasks run in order to provision this machine, each
	// given inline or by reference. Takes precedence over hardware annotations and the
	// cluster's tasks or template. Mutually exclusive with TemplateInline and TemplateRef.
	//
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=32
	Tasks []MachineTask `json:"tasks,omitempty"`

	// References are added to the machine's Workflow as spec.references, so that templates in
	// the Workflow's spec, such as vars, can read the objects they name as
	// {{ .references.<key> }}. CAPT renders each reference's name and namespace as Go templates
	// with the machine's variables (see WorkflowReference) when it creates the Workflow. Each
	// must resolve into the machine's namespace. They apply only to a machine provisioned from
	// tasks.
	//
	// +optional
	// +kubebuilder:validation:MaxProperties=16
	References map[string]WorkflowReference `json:"references,omitempty"`

	// Vars are added to the machine's Workflow as spec.vars, unchanged. Tinkerbell renders them
	// with the Workflow's references and Hardware, and Tasks read them as
	// {{ .workflow.spec.vars.<key> }}. They apply only to a machine provisioned from tasks.
	//
	// +optional
	// +kubebuilder:validation:MaxProperties=32
	Vars map[string]string `json:"vars,omitempty"`

	// ReuseInstalledImage lets CAPT power on Hardware that a previous machine left installed,
	// instead of provisioning it, when the disk has what this machine would install. That
	// takes the word of the bootstrap provider on both ends: the deleted Machine carried
	// infrastructure.cluster.x-k8s.io/reusable-image once its disk was wiped of configuration
	// and data, and this Machine carries infrastructure.cluster.x-k8s.io/installed-image
	// with the same value (CABPT sets both for a TalosConfig with resetOnDelete). The
	// Hardware must have a BMC, and the machine the address the previous one had. In every
	// other case the machine is provisioned as usual.
	//
	// No Workflow runs for a reused disk, so nothing the Tasks or the template do beyond
	// installing the image is repeated.
	//
	// +optional
	ReuseInstalledImage bool `json:"reuseInstalledImage,omitempty"`

	// TemplateInline is an inline Tinkerbell Template definition for this machine.
	// Takes precedence over hardware annotations and cluster-level templates.
	// Mutually exclusive with Tasks and TemplateRef.
	// This field is deprecated; use tasks.
	//
	// +optional
	TemplateInline string `json:"templateInline,omitempty"`

	// TemplateRef is a reference to an existing Tinkerbell Template object whose spec.data will
	// be used as the template for this machine. Takes precedence over hardware annotations and
	// cluster-level templates. Mutually exclusive with Tasks and TemplateInline.
	// When Namespace is omitted, defaults to the Hardware's namespace.
	// This field is deprecated; use tasks.
	//
	// +optional
	TemplateRef *ObjectRef `json:"templateRef,omitempty"`

	// HardwareAffinity allows filtering for hardware.
	// +optional
	HardwareAffinity *HardwareAffinity `json:"hardwareAffinity,omitempty"`

	// Interruptible makes the machine use Hardware that can be taken back at any time: Hardware
	// labelled infrastructure.cluster.x-k8s.io/interruptible=true, and no other. A machine that
	// does not set it never selects such Hardware. Immutable once Hardware is selected.
	// +optional
	Interruptible bool `json:"interruptible,omitempty"`

	// BootOptions are options that control the booting of Hardware. They apply to a template,
	// and to tasks whose entries set no bootOptions, where they go on the first entry.
	// +optional
	BootOptions BootOptions `json:"bootOptions,omitempty"`

	// AddressFromPool names a Cluster API IPAM pool an address is claimed from for the
	// machine's primary network interface (spec.interfaces[0] on the selected Hardware).
	// The allocated address, netmask and gateway are written to that interface's DHCP
	// reservation, so Tinkerbell hands the machine that address, and it is reported as the
	// machine's address. Immutable once Hardware is selected.
	// +optional
	AddressFromPool *ipamv1.IPPoolReference `json:"addressFromPool,omitempty"`

	// Deprovision is run on the Hardware when the machine is deleted, before it is powered off
	// and released. It is read at deletion time, so changing it never touches a running machine.
	// It needs a Hardware with a BMC that was provisioned; otherwise it is skipped.
	// +optional
	Deprovision *Deprovision `json:"deprovision,omitempty"`
}

// TinkerbellMachineSpec defines the desired state of TinkerbellMachine.
// It embeds TinkerbellMachineConfig (user-intent fields from the template) and adds
// controller-managed fields that are set at runtime during hardware selection.
// The embedded fields flatten into the JSON spec, so the CRD schema is unchanged.
type TinkerbellMachineSpec struct {
	TinkerbellMachineConfig `json:",inline"`

	// HardwareName is the name of the Hardware resource selected for this machine.
	// Set by the controller during hardware selection — not user-configurable.
	// Immutable once set (enforced by webhook).
	HardwareName string `json:"hardwareName,omitempty"`

	// ProviderID is the unique identifier for this machine instance.
	// Format: tinkerbell://<namespace>/<hardware-name>
	// Set by the controller during hardware selection — not user-configurable.
	// Immutable once set (enforced by webhook).
	// Part of the CAPI InfrastructureMachine contract (must be in spec).
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	ProviderID string `json:"providerID,omitempty"`
}

// BootOptions are options that control the booting of Hardware.
type BootOptions struct {
	// ISOURL is the URL of the ISO that will be one-time booted.
	// A HardwareRef that contains a spec.BmcRef must be provided.
	//
	// The format of the ISOURL must be http://$IP:$Port/iso/hook.iso
	// The name of the ISO file must have the .iso extension, but the name can be anything.
	// The $IP and $Port should generally point to the IP and Port of the Smee server
	// as this is where the ISO patching endpoint lives.
	// The controller will append the MAC address of the hardware in the ISO URL
	// right before the iso file name in the URL.
	// MAC address is then used to retrieve hardware specific information such as
	// IPAM info, custom kernel cmd line args and populate the worker ID for the tink worker/agent.
	// For ex. the above format would be replaced to http://$IP:$Port/iso/<macAddress>/hook.iso
	//
	// BootMode must be set to "isoboot".
	// +optional
	// +kubebuilder:validation:Format=uri
	ISOURL string `json:"isoURL,omitempty"`

	// BootMode is the type of booting that will be done. One of "netboot", "isoboot", or "customboot".
	// +optional
	// +kubebuilder:validation:Enum=netboot;isoboot;iso;customboot
	BootMode tinkv1.BootMode `json:"bootMode,omitempty"`

	// CustombootConfig is the configuration for the "customboot" boot mode.
	// This allows users to define custom BMC Actions.
	CustombootConfig tinkv1.CustombootConfig `json:"custombootConfig,omitempty,omitzero"`
}

// HardwareAffinity defines the required and preferred hardware affinities.
type HardwareAffinity struct {
	// Required are the required hardware affinity terms.  The terms are OR'd together, hardware must match one term to
	// be considered.
	// +optional
	Required []HardwareAffinityTerm `json:"required,omitempty"`
	// Preferred are the preferred hardware affinity terms. Hardware matching these terms are preferred according to the
	// weights provided, but are not required.
	// +optional
	Preferred []WeightedHardwareAffinityTerm `json:"preferred,omitempty"`
}

// HardwareAffinityTerm is used to select for a particular existing hardware resource.
type HardwareAffinityTerm struct {
	// LabelSelector is used to select for particular hardware by label.
	LabelSelector metav1.LabelSelector `json:"labelSelector"`
}

// WeightedHardwareAffinityTerm is a HardwareAffinityTerm with an associated weight.  The weights of all the matched
// WeightedHardwareAffinityTerm fields are added per-hardware to find the most preferred hardware.
type WeightedHardwareAffinityTerm struct {
	// Weight associated with matching the corresponding hardwareAffinityTerm, in the range 1-100.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100
	Weight int32 `json:"weight"`
	// HardwareAffinityTerm is the term associated with the corresponding weight.
	HardwareAffinityTerm HardwareAffinityTerm `json:"hardwareAffinityTerm"`
}

// TinkerbellMachineStatus defines the observed state of TinkerbellMachine.
type TinkerbellMachineStatus struct {
	// Ready is true when the provider resource is ready.
	// +optional
	Ready bool `json:"ready"`

	// Initialization provides observations of the TinkerbellMachine initialization process.
	// NOTE: Fields in this struct are part of the Cluster API contract and are used to orchestrate initial Machine provisioning.
	// +optional
	Initialization *TinkerbellMachineInitializationStatus `json:"initialization,omitempty"`

	// Addresses contains the Tinkerbell device associated addresses.
	Addresses []corev1.NodeAddress `json:"addresses,omitempty"`

	// State is the status of the Tinkerbell device instance for this machine.
	// +optional
	State *TinkerbellResourceStatus `json:"state,omitempty"`

	// TargetNamespace is the resolved namespace where Tinkerbell resources
	// (Template, Workflow, Job) for this machine are created.
	// It is computed once during hardware selection and persisted so that subsequent
	// reconcile loops (including deletion when the Hardware object may be gone) always
	// target the correct namespace without re-deriving it.
	// +optional
	TargetNamespace string `json:"targetNamespace,omitempty"`

	// FailureDomain is the failure domain of the selected Hardware: the value of its
	// infrastructure.cluster.x-k8s.io/failure-domain label. Cluster API v1.13 and later copy it to
	// the Machine's status.failureDomain; the Machine's spec.failureDomain is the domain it was
	// placed in.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=256
	FailureDomain string `json:"failureDomain,omitempty"`

	// Interruptible reports that the selected Hardware can be taken back at any time: it carries
	// the label infrastructure.cluster.x-k8s.io/interruptible=true. Cluster API then labels the
	// machine's Node cluster.x-k8s.io/interruptible.
	// NOTE: this field is part of the Cluster API contract.
	// +optional
	Interruptible *bool `json:"interruptible,omitempty"`

	// ProvisioningAttempts is how many Workflows CAPT has created to provision this machine. A
	// Workflow that fails or times out is recreated until --max-provisioning-attempts is reached.
	// +optional
	ProvisioningAttempts int32 `json:"provisioningAttempts,omitempty"`

	// Conditions defines current service state of the TinkerbellMachine.
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// Any transient errors that occur during the reconciliation of Machines
	// can be added as events to the Machine object and/or logged in the
	// controller's output.
	// +optional
	ErrorReason *string `json:"errorReason,omitempty"`

	// ErrorMessage will be set in the event that there is a terminal problem
	// reconciling the Machine and will contain a more verbose string suitable
	// for logging and human consumption.
	//
	// This field should not be set for transitive errors that a controller
	// faces that are expected to be fixed automatically over
	// time (like service outages), but instead indicate that something is
	// fundamentally wrong with the Machine's spec or the configuration of
	// the controller, and that manual intervention is required. Examples
	// of terminal errors would be invalid combinations of settings in the
	// spec, values that are unsupported by the controller, or the
	// responsible controller itself being critically misconfigured.
	//
	// Any transient errors that occur during the reconciliation of Machines
	// can be added as events to the Machine object and/or logged in the
	// controller's output.
	// +optional
	ErrorMessage *string `json:"errorMessage,omitempty"`
}

// TinkerbellMachineInitializationStatus provides observations of the TinkerbellMachine initialization process.
// +kubebuilder:validation:MinProperties=1
type TinkerbellMachineInitializationStatus struct {
	// provisioned is true when the infrastructure provider reports that the Machine's infrastructure is fully provisioned.
	// NOTE: this field is part of the Cluster API contract, and it is used to orchestrate initial Machine provisioning.
	// +optional
	Provisioned *bool `json:"provisioned,omitempty"`
}

// GetConditions returns the conditions for the TinkerbellMachine.
func (m *TinkerbellMachine) GetConditions() []metav1.Condition {
	return m.Status.Conditions
}

// SetConditions sets the conditions on the TinkerbellMachine.
func (m *TinkerbellMachine) SetConditions(conditions []metav1.Condition) {
	m.Status.Conditions = conditions
}

// +kubebuilder:subresource:status
// +kubebuilder:object:root=true
// +kubebuilder:resource:path=tinkerbellmachines,scope=Namespaced,categories=cluster-api
// +kubebuilder:storageversion
// +kubebuilder:printcolumn:name="Cluster",type="string",JSONPath=".metadata.labels.cluster\\.x-k8s\\.io/cluster-name",description="Cluster to which this TinkerbellMachine belongs"
// +kubebuilder:printcolumn:name="State",type="string",JSONPath=".status.state",description="Tinkerbell instance state"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.ready",description="Machine ready status"
// +kubebuilder:printcolumn:name="InstanceID",type="string",JSONPath=".spec.providerID",description="Tinkerbell instance ID"
// +kubebuilder:printcolumn:name="Machine",type="string",JSONPath=".metadata.ownerReferences[?(@.kind==\"Machine\")].name",description="Machine object which owns with this TinkerbellMachine"

// TinkerbellMachine is the Schema for the tinkerbellmachines API.
type TinkerbellMachine struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   TinkerbellMachineSpec   `json:"spec,omitempty"`
	Status TinkerbellMachineStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// TinkerbellMachineList contains a list of TinkerbellMachine.
type TinkerbellMachineList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []TinkerbellMachine `json:"items"`
}
