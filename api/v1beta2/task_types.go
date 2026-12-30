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

// The types in this file are CAPT's own copies of the Tinkerbell v1alpha2 Task and boot option
// types that TinkerbellMachine embeds (spec.tasks[].taskInline and spec.tasks[].bootOptions), as
// Tinkerbell's api v0.28.1 defined them. CAPT keeps them so that its API does not change whenever
// Tinkerbell's does: the machine controller converts them to the Tinkerbell types it creates
// objects with.

// TaskSpec defines the desired state of a Task.
type TaskSpec struct {
	// Actions are the list of individual Actions that are part of this Task.
	Actions []TaskAction `json:"actions"`

	// Env variables here are added to all Actions in the Task.
	// +optional
	Env map[string]string `json:"env,omitempty"`

	// References are dynamic and defined by the user.
	// These will be available to use in Actions as template dot notation.
	//
	// For example, given the following reference:
	//
	// References:
	//   config:
	//     name: my-config
	//     namespace: tinkerbell
	//     resource: configmaps
	//     version: v1
	//
	// The following Action template string can be used access the reference:
	//
	// {{ .references.config.data.my-key }}
	//
	// +optional
	References map[string]TaskReference `json:"references,omitempty"`

	// Vars are custom variables that can be filled with arbitrary key-value pairs.
	// +optional
	Vars map[string]string `json:"vars,omitempty"`

	// Volumes defined here are added to all Actions in the Task.
	// +optional
	Volumes []TaskVolume `json:"volumes,omitempty"`
}

// TaskAction represents a Task Action.
type TaskAction struct {
	// Name is a human readable name for the Action.
	Name string `json:"name" yaml:"name"`

	// If determines whether the Action is executed. It is a string boolean:
	// the rendered value must be "true", "false", or "" (empty). Empty or
	// unset is treated as true. Rendered values other than "true", "false",
	// or "" are treated as false. The "true" and "false" values are case-insensitive,
	// so "True", "TRUE", "False", "FALSE" are all valid.
	//
	// The value is typically a Go template that evaluates to the boolean, e.g.
	// "{{ eq .hardware.spec.arch \"amd64\" }}". Templating runs before
	// the result is parsed, so the template output — not the raw field — is what
	// must resolve to true/false/"".
	// +optional
	If string `json:"if,omitempty,omitzero" yaml:"if,omitempty,omitzero"`

	// Image is an OCI image. Should generally be a fully qualified OCI image reference.
	// For example, quay.io/tinkerbell/actions/image2disk:v1.0.0 or docker.io/library/alpine:3.23
	Image string `json:"image" yaml:"image"`

	// Command defines the command to use when launching the image. It overrides the default command
	// (entrypoint) of the Action image. It is the path to an executable program, or a program name
	// resolved through the image's PATH, as Docker does. When omitted, the image's default
	// command/entrypoint is used.
	// +kubebuilder:validation:Pattern=`^\S+$`
	// +optional
	Command string `json:"command,omitempty,omitzero" yaml:"command,omitempty,omitzero"`

	// Args are a set of arguments to be passed to the command executed by the container on launch.
	// +optional
	Args []string `json:"args,omitempty,omitzero" yaml:"args,omitempty,omitzero"`

	// Env defines environment variables that will be available inside a container.
	// +optional
	Env map[string]string `json:"env,omitempty,omitzero" yaml:"env,omitempty,omitzero"`

	// Volumes defines the volumes that will be mounted into the container.
	// +optional
	Volumes []TaskVolume `json:"volumes,omitempty,omitzero" yaml:"volumes,omitempty,omitzero"`

	// Namespaces defines the Linux namespaces with which the container should configured.
	// +optional
	Namespaces TaskNamespaces `json:"namespaces,omitempty,omitzero" yaml:"namespaces,omitempty,omitzero"`

	// Retries is the number of times the Action should be run until completed successfully.
	// Zero value means no retries.
	// +kubebuilder:validation:Minimum=0
	Retries int `json:"retries,omitempty,omitzero" yaml:"retries,omitempty,omitzero"`

	// TimeoutSeconds is the total number of seconds the Action is allowed to run without completing
	// before marking it as timed out.
	// This includes all retries.
	TimeoutSeconds *int64 `json:"timeoutSeconds,omitempty,omitzero" yaml:"timeoutSeconds,omitempty,omitzero"`

	// Background or Detach indicates that the Action should be run in the background and not block the execution of other Actions.
	// The Action will report back as successful before the Action is executed in the background.
	// Then the Action will be run in the background and move on to the next Action immediately without waiting for completion.
	// This is useful for Actions that do things like kexec, reboot, or power off a machine.
	// +optional
	Background bool `json:"background,omitempty,omitzero" yaml:"background,omitempty,omitzero"`
}

// TaskVolume is a specification for mounting a location on a Host into an Action container.
// Volumes take the form {SRC-VOLUME-NAME | SRC-HOST-DIR}:TGT-CONTAINER-DIR:OPTIONS.
// When specifying a VOLUME-NAME that does not exist it will be created for you.
// Examples:
//
// Read-only bind mount bound to /data
//
//	/etc/data:/data:ro
//
// Writable volume name bound to /data
//
//	shared_volume:/data
//
// See https://docs.docker.com/storage/volumes/ for additional details.
type TaskVolume string

// TaskNamespaces defines the Linux namespaces to use for the container.
// See https://man7.org/linux/man-pages/man7/namespaces.7.html.
type TaskNamespaces struct {
	// Network defines the network namespace.
	// +optional
	Network string `json:"network,omitempty,omitzero" yaml:"network,omitempty,omitzero"`

	// PID defines the PID namespace
	// +optional
	PID string `json:"pid,omitempty,omitzero" yaml:"pid,omitempty,omitzero"`
}

// TaskReference identifies a Kubernetes object, of any kind, whose contents are made available to templating.
type TaskReference struct {
	// Group of the referent. Empty for the core API group.
	// More info: https://kubernetes.io/docs/reference/using-api/#api-groups
	// +optional
	Group string `json:"group,omitempty"`

	// Name of the referent.
	// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names
	// +required
	Name string `json:"name,omitempty"`

	// Namespace of the referent. Leave empty for cluster-scoped resources.
	// More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/namespaces/
	// +optional
	Namespace string `json:"namespace,omitempty"`

	// Resource of the referent. Must be the pluralized kind of the referent. Must be all lowercase.
	// More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#types-kinds
	// +required
	Resource string `json:"resource,omitempty"`

	// API version of the referent.
	// More info: https://kubernetes.io/docs/reference/using-api/#api-versioning
	// +required
	Version string `json:"version,omitempty"`
}

// TaskBootMode is the type of booting a task's boot options carry out.
type TaskBootMode string

// The boot modes of a task's boot options.
const (
	BootModeNetboot    TaskBootMode = "netboot"
	BootModeIsoboot    TaskBootMode = "isoboot"
	BootModeCustomboot TaskBootMode = "customboot"
)

// TaskBootOptions are options that control the booting of Hardware.
type TaskBootOptions struct {
	// ToggleNetboot indicates whether the the field in the associated Hardware for allowing network booting should
	// be enabled before the Task is executed and disabled after the Task has completed successfully.
	// A Hardware Reference must be provided.
	// +optional
	ToggleNetboot bool `json:"toggleNetboot,omitempty"`

	// ISOURL is the URL of the ISO that will be one-time booted.
	// When this field is set, a job.bmc.tinkerbell.org object will be created
	// for getting the associated Hardware into a CDROM booting state.
	// A Workflow Hardware Reference that contains a bmc must be provided.
	// BootMode must be set to "isoboot".
	// +optional
	// +kubebuilder:validation:Format=uri
	ISOURL string `json:"isoURL,omitempty"`

	// BootMode is the type of booting that will be done. One of "netboot", "isoboot", or "customboot".
	// +optional
	// +kubebuilder:validation:Enum=netboot;isoboot;customboot
	BootMode TaskBootMode `json:"bootMode,omitempty"`

	// Customboot is the configuration for the "customboot" boot mode.
	// This allows users to define custom BMC Operations for pre and post a Task.
	// +optional
	Customboot *TaskCustomboot `json:"customboot,omitempty,omitzero"`
}

// TaskCustomboot defines the configuration for the customboot boot mode.
type TaskCustomboot struct {
	// PreOperations are the BMC operations that will be run before any Task Actions.
	// In most cases these operations should get a machine into a state where a Tink Agent is running.
	// A Tinkerbell Workflow task takes at most 32.
	// +kubebuilder:validation:MaxItems=32
	PreOperations []BMCOperations `json:"preOperations,omitempty"`
	// PostOperations are the BMC operations that will be run after all Task Actions have completed.
	// In most cases these operations should get a machine into a state where it can be powered off or rebooted and remove any mounted virtual media.
	// These operations will be run only if all the associated Task Actions complete successfully.
	// A Tinkerbell Workflow task takes at most 32.
	// +kubebuilder:validation:MaxItems=32
	PostOperations []BMCOperations `json:"postOperations,omitempty"`
}

// IsZero reports whether the boot options ask for nothing.
func (b TaskBootOptions) IsZero() bool {
	return b.ISOURL == "" && !b.ToggleNetboot && b.BootMode == "" && (b.Customboot == nil || b.Customboot.IsZero())
}

// IsZero reports whether there are no customboot operations.
func (c TaskCustomboot) IsZero() bool {
	return len(c.PreOperations) == 0 && len(c.PostOperations) == 0
}

// The power actions, boot devices and virtual media kinds of BMC operations.
const (
	PowerActionOn      BMCPowerAction = "on"
	PowerActionHardOff BMCPowerAction = "off"
	PowerActionSoftOff BMCPowerAction = "soft"
	PowerActionCycle   BMCPowerAction = "cycle"
	PowerActionReset   BMCPowerAction = "reset"
	PowerActionStatus  BMCPowerAction = "status"

	BootDevicePXE   BMCBootDevice = "pxe"
	BootDeviceDisk  BMCBootDevice = "disk"
	BootDeviceBIOS  BMCBootDevice = "bios"
	BootDeviceCDROM BMCBootDevice = "cdrom"
	BootDeviceSafe  BMCBootDevice = "safe"

	// VirtualMediaCD represents a virtual CD-ROM.
	VirtualMediaCD BMCVirtualMediaKind = "CD"
)

// BMCBootDevice represents boot device of the Machine.
type BMCBootDevice string

// BMCVirtualMediaKind represents the kind of virtual media.
type BMCVirtualMediaKind string

// BMCPowerAction represents the power control operation on the baseboard management.
// +kubebuilder:validation:Enum=on;off;soft;status;cycle;reset
type BMCPowerAction string

// BMCVirtualMediaAction represents a virtual media action.
type BMCVirtualMediaAction struct {
	// mediaURL represents the URL of the image to be inserted into the virtual media, or empty to eject media.
	MediaURL string `json:"mediaURL,omitempty"`

	// Kind represents the kind of virtual media.
	Kind BMCVirtualMediaKind `json:"kind"`
}

// BMCBootDeviceConfig represents the configuration for setting a boot device.
// By default, the boot device is set for the next boot only. If Persistent is set to true, the boot device is set persistently as the first boot device.
type BMCBootDeviceConfig struct {
	// Name is the name of the device to set as the first boot device.
	Name BMCBootDevice `json:"name,omitempty"`

	// Persistent indicates whether the boot device should be set persistently as the first boot device.
	Persistent bool `json:"persistent,omitempty"`

	// EFIBoot indicates whether the boot device should be set to efiboot mode.
	EFIBoot bool `json:"efiBoot,omitempty"`
}

// BMCNetworkBootConfig represents the configuration for enabling/disabling network boot protocol
// capabilities (UEFI HTTP Boot, legacy PXE) in BIOS/UEFI firmware, and for pointing UEFI HTTP
// Boot at a boot image URL. Unlike BootDevice (which selects among existing boot options), this
// creates or removes the boot options themselves. HTTPBootEnabled, PXEBootEnabled, HTTPBootURL,
// and HTTPBootTLSMode are independent — any combination may be set at once; a nil field leaves
// that setting untouched.
// +kubebuilder:validation:MinProperties:=1
type BMCNetworkBootConfig struct {
	// HTTPBootEnabled enables (true) or disables (false) UEFI HTTP Boot capability, IPv4 and
	// IPv6 both.
	HTTPBootEnabled *bool `json:"httpBootEnabled,omitempty"`

	// PXEBootEnabled enables (true) or disables (false) legacy PXE boot capability.
	PXEBootEnabled *bool `json:"pxeBootEnabled,omitempty"`

	// HTTPBootURL sets the URL UEFI HTTP Boot fetches its boot image from, via the standard
	// Redfish ComputerSystem.Boot.HttpBootUri property. Independent of HTTPBootEnabled: setting
	// the URL does not enable the capability, and enabling the capability does not require a URL.
	// +kubebuilder:validation:Format=uri
	// +kubebuilder:validation:XValidation:rule="self.startsWith('http://') || self.startsWith('https://')",message="httpBootURL must be an http or https URL"
	HTTPBootURL *string `json:"httpBootURL,omitempty"`

	// HTTPBootTLSMode sets the TLS authentication mode UEFI HTTP Boot uses to connect to the HTTP
	// boot server: "None" allows fetching the boot image over plain HTTP, "OneWay" requires HTTPS
	// with the server authenticated by the client. Some hardware defaults to "OneWay", which
	// rejects an HTTPBootURL that isn't HTTPS. Independent of HTTPBootEnabled and HTTPBootURL.
	// +kubebuilder:validation:Enum=None;OneWay
	HTTPBootTLSMode *string `json:"httpBootTLSMode,omitempty"`
}

// BMCSecureBootOperation changes a machine's UEFI Secure Boot. Exactly one field must be set; to
// make several changes, use one operation per change. Operations are sent to the BMC in the
// order they are listed, but when the BMC applies them (typically on the next reboot) is up to
// the BMC.
// +kubebuilder:validation:MinProperties:=1
// +kubebuilder:validation:MaxProperties:=1
type BMCSecureBootOperation struct {
	// Enabled turns UEFI Secure Boot on (true) or off (false).
	Enabled *bool `json:"enabled,omitempty"`

	// Policy is which Secure Boot keys the platform uses: Standard uses the platform's default
	// keys, Custom lets the keys be changed through the BMC. This is distinct from enabling
	// Secure Boot itself and from the standardized Setup/Audit/User/Deployed platform mode. Not
	// every BMC supports it; the operation fails with the BMC's error if it doesn't.
	Policy BMCSecureBootPolicy `json:"policy,omitempty"`

	// ResetKeys resets or deletes Secure Boot keys, in all key databases or in one.
	ResetKeys *BMCSecureBootResetKeys `json:"resetKeys,omitempty"`

	// CertificateImport imports a certificate into a single Secure Boot key database.
	CertificateImport *BMCSecureBootCertificateImport `json:"certificateImport,omitempty"`
}

// BMCSecureBootPolicy is which Secure Boot keys a platform uses.
// +kubebuilder:validation:Enum=Standard;Custom
type BMCSecureBootPolicy string

const (
	// SecureBootPolicyStandard uses the platform's default Secure Boot keys.
	SecureBootPolicyStandard BMCSecureBootPolicy = "Standard"

	// SecureBootPolicyCustom lets the Secure Boot keys be changed through the BMC.
	SecureBootPolicyCustom BMCSecureBootPolicy = "Custom"
)

// BMCSecureBootResetKeys is a reset of UEFI Secure Boot keys.
// +kubebuilder:validation:XValidation:rule="!has(self.database) || self.resetType != 'DeletePK'",message="DeletePK can't be used with a database; it applies to PK only"
type BMCSecureBootResetKeys struct {
	// Database is the UEFI Secure Boot key database to reset. Unset means every database, PK
	// included. PK is not offered; use DeletePK, without a database, to clear it.
	// +kubebuilder:validation:Enum=KEK;db;dbx
	Database string `json:"database,omitempty"`

	// ResetType is the type of key reset: ResetAllKeysToDefault restores the keys to their
	// platform defaults, DeleteAllKeys deletes them, and DeletePK deletes only PK. DeleteAllKeys
	// on every database and DeletePK both put the firmware in Setup Mode.
	// +kubebuilder:validation:Enum=ResetAllKeysToDefault;DeleteAllKeys;DeletePK
	ResetType string `json:"resetType"`
}

// BMCSecureBootCertificateImport is an import of a certificate into a single UEFI Secure Boot key
// database, without touching any other database (e.g. leaving PK, and therefore Setup Mode,
// untouched).
type BMCSecureBootCertificateImport struct {
	// Database is the UEFI Secure Boot key database to import the certificate into.
	// +kubebuilder:validation:Enum=PK;KEK;db;dbx
	Database string `json:"database"`

	// CertificatePEMConfigMapRef references the key of a ConfigMap, in the namespace of the
	// machine's Workflow, that holds the PEM-encoded certificate to import.
	CertificatePEMConfigMapRef BMCConfigMapKeyReference `json:"certificatePEMConfigMapRef"`
}

// BMCConfigMapKeyReference references a key of a ConfigMap.
type BMCConfigMapKeyReference struct {
	// Name of the ConfigMap.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// Key within the ConfigMap's data.
	// +kubebuilder:validation:MinLength=1
	Key string `json:"key"`
}

func (b BMCBootDevice) String() string {
	return string(b)
}

func (v BMCVirtualMediaKind) String() string {
	return string(v)
}

func (p BMCPowerAction) String() string {
	return string(p)
}

// BMCOperations defines the operations that can be performed against a BMC.
// Only a single field in the struct should be defined at any given time
// as only one operation can be performed at a time.
// For example either PowerAction or BootDevice.
// +kubebuilder:validation:XValidation:rule="(has(self.powerAction) ? 1 : 0) + (has(self.bootDevice) ? 1 : 0) + (has(self.virtualMediaAction) ? 1 : 0) + (has(self.networkBootConfig) ? 1 : 0) + (has(self.secureBoot) ? 1 : 0) == 1",message="only one of powerAction, bootDevice, virtualMediaAction, networkBootConfig, or secureBoot can be specified"
type BMCOperations struct {
	// PowerAction represents a baseboard management power operation.
	// +kubebuilder:validation:Enum=on;off;soft;status;cycle;reset
	PowerAction *BMCPowerAction `json:"powerAction,omitempty"`

	// BootDevice is the device to set as the first boot device on the Machine.
	BootDevice *BMCBootDeviceConfig `json:"bootDevice,omitempty"`

	// VirtualMediaAction represents a baseboard management virtual media insert/eject.
	VirtualMediaAction *BMCVirtualMediaAction `json:"virtualMediaAction,omitempty"`

	// NetworkBootConfig enables/disables network boot protocol capabilities (UEFI HTTP Boot,
	// legacy PXE) in BIOS/UEFI firmware, and/or sets the URL UEFI HTTP Boot fetches its boot
	// image from. Support for the specific BMC vendor is implemented in bmclib.
	NetworkBootConfig *BMCNetworkBootConfig `json:"networkBootConfig,omitempty"`

	// SecureBoot changes the machine's UEFI Secure Boot: turns it on or off, chooses the key
	// policy, resets keys, or imports a certificate.
	SecureBoot *BMCSecureBootOperation `json:"secureBoot,omitempty"`

	// TimeoutSeconds defines the maximum time in seconds the Operation is allowed to run.
	// If not defined, the default from the runtime is used.
	TimeoutSeconds int64 `json:"timeoutSeconds,omitempty"`
}
