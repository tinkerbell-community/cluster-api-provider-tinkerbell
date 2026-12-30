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

package v1beta1

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"text/template"

	tinkconversion "github.com/tinkerbell/tinkerbell/api/conversion"
	rufiov1 "github.com/tinkerbell/tinkerbell/api/v1alpha1/bmc"
	tinkv1 "github.com/tinkerbell/tinkerbell/api/v1alpha1/tinkerbell"
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/json"
	"k8s.io/utils/ptr"

	infrav2 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// v1beta1 describes how a machine is provisioned in Tinkerbell v1alpha1 terms: a Template and
// boot options of BMC actions. v1beta2, the hub, only has Tinkerbell v1alpha2 terms: Tasks and
// boot options of BMC operations. The conversions in this file translate between the two, the
// way Tinkerbell converts its own kinds:
//
//   - a v1beta1 object's v1alpha1 content is converted to its v1alpha2 form, and what v1beta2
//     cannot represent is kept in the infrav2.AnnotationV1Beta1 annotation of the v1beta2
//     object, so that the object reads back through v1beta1 as it was written, for as long as
//     the converted content is not changed through v1beta2;
//   - a v1beta2 object is kept whole in the dataAnnotation annotation of the v1beta1 object it
//     is converted to, so that what v1beta1 has no field for survives a write through v1beta1;
//   - a Template named by reference is not read by a conversion, which reads nothing. As
//     Tinkerbell does for a v1alpha1 Workflow's templateRef, the reference is carried by an
//     annotation of the v1beta2 object, infrav2.AnnotationTemplateRef, and the controller runs
//     the Tasks Tinkerbell translated the Template to;
//   - v1alpha1 content that has no v1alpha2 form is not converted, and the
//     infrav2.AnnotationNotTranslated annotation of the v1beta2 object says why. A conversion
//     never fails for it: the validating webhooks reject such an object when it is written.

// dataAnnotation is the annotation key that conversion logic uses to retain
// hub-only data during down-conversion so that a subsequent up-conversion is
// lossless. This matches the constant defined by sigs.k8s.io/cluster-api/util/conversion.
const dataAnnotation = "cluster.x-k8s.io/conversion-data"

// machineWorkerKey is the one hardwareMap key of the Workflows CAPT created for v1beta1
// machines: the worker of a template task that runs on the machine is {{.device_1}}.
const machineWorkerKey = "device_1"

// maxTaskEntryName is the longest name of a tasks entry.
const maxTaskEntryName = 63

// maxTaskEntries is the most entries tasks can have.
const maxTaskEntries = 32

var invalidEntryNameChars = regexp.MustCompile(`[^a-z0-9-]+`)

// stash is the v1beta1 data a v1beta2 object has no field for, kept in its
// infrav2.AnnotationV1Beta1 annotation.
type stash struct {
	ImageLookupFormat       string `json:"imageLookupFormat,omitempty"`
	ImageLookupBaseRegistry string `json:"imageLookupBaseRegistry,omitempty"`
	ImageLookupOSDistro     string `json:"imageLookupOSDistro,omitempty"`
	ImageLookupOSVersion    string `json:"imageLookupOSVersion,omitempty"`

	// TemplateOverride is the object's v1alpha1 Template. TasksHash is the hash of the tasks the
	// conversion gave the v1beta2 object for it: while the object's tasks have that hash, they
	// are that Template, and it is restored.
	TemplateOverride string `json:"templateOverride,omitempty"`
	TasksHash        string `json:"tasksHash,omitempty"`

	// BootOptions are the v1beta1 boot options, when their v1beta2 form does not convert back
	// to them, and BootOptionsHash the hash of that form.
	BootOptions     *BootOptions `json:"bootOptions,omitempty"`
	BootOptionsHash string       `json:"bootOptionsHash,omitempty"`

	// HardwareName and ProviderID are those of a machine template, which v1beta2 templates do
	// not have.
	HardwareName string `json:"hardwareName,omitempty"`
	ProviderID   string `json:"providerID,omitempty"`
}

// marshalData serializes src (minus metadata) into a JSON annotation on dst.
// This preserves hub-only fields when down-converting to a spoke version.
func marshalData(src, dst metav1.Object) error {
	u, err := runtime.DefaultUnstructuredConverter.ToUnstructured(src)
	if err != nil {
		return err
	}
	delete(u, "metadata")

	data, err := json.Marshal(u)
	if err != nil {
		return err
	}
	setAnnotation(dst, dataAnnotation, string(data))
	return nil
}

// unmarshalData retrieves stashed JSON from the annotation and deserializes it
// into to. Returns (true, nil) if data was found, (false, nil) if absent.
func unmarshalData(from metav1.Object, to interface{}) (bool, error) {
	data, ok := from.GetAnnotations()[dataAnnotation]
	if !ok {
		return false, nil
	}
	if err := json.Unmarshal([]byte(data), to); err != nil {
		return false, err
	}
	return true, nil
}

func setAnnotation(obj metav1.Object, key, value string) {
	annotations := obj.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[key] = value
	obj.SetAnnotations(annotations)
}

func deleteAnnotations(obj metav1.Object, keys ...string) {
	annotations := obj.GetAnnotations()
	for _, key := range keys {
		delete(annotations, key)
	}
	if len(annotations) == 0 {
		annotations = nil
	}
	obj.SetAnnotations(annotations)
}

// hashTasks returns the hash of tasks. No tasks hash the same whether nil or empty.
func hashTasks(tasks []infrav2.MachineTask) string {
	if len(tasks) == 0 {
		return hash(nil)
	}

	return hash(tasks)
}

// hash returns the hash of v, as it is stored.
func hash(v any) string {
	// Encoding the API types does not fail.
	data, _ := json.Marshal(v)
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:])
}

// writeStash records s and why the object's v1alpha1 content was not translated, if it was
// not, on the v1beta2 object hub, replacing what an earlier conversion recorded.
func writeStash(hub metav1.Object, s stash, notTranslated string) error {
	deleteAnnotations(hub, dataAnnotation, infrav2.AnnotationV1Beta1, infrav2.AnnotationNotTranslated)

	if notTranslated != "" {
		setAnnotation(hub, infrav2.AnnotationNotTranslated, notTranslated)
	}

	if reflect.DeepEqual(s, stash{}) {
		return nil
	}

	data, err := json.Marshal(s)
	if err != nil {
		return err
	}

	setAnnotation(hub, infrav2.AnnotationV1Beta1, string(data))

	return nil
}

// readStash returns what a conversion from v1beta1 recorded on the v1beta2 object hub. A stash
// that cannot be read is ignored: the object then converts from its own fields alone.
func readStash(hub metav1.Object) stash {
	var s stash

	if data, ok := hub.GetAnnotations()[infrav2.AnnotationV1Beta1]; ok {
		if err := json.Unmarshal([]byte(data), &s); err != nil {
			return stash{}
		}
	}

	return s
}

// templateTasks returns the tasks of a v1beta1 object: those its Template converts to, or, for
// an object without one, those of the v1beta2 object it was converted from. When the Template
// does not convert it returns the reason.
func templateTasks(templateOverride string, restored []infrav2.MachineTask, funcs template.FuncMap) (tasks []infrav2.MachineTask, notTranslated string) {
	if templateOverride == "" {
		return restored, ""
	}

	tasks, reason := convertTemplate(templateOverride, funcs)
	if reason != "" {
		return nil, "templateOverride has no Tinkerbell v1alpha2 form: " + reason
	}

	return tasks, ""
}

// templateRefAnnotation returns the value of the infrav2.AnnotationTemplateRef annotation for
// ref: <name>, or <namespace>/<name>.
func templateRefAnnotation(ref *ObjectRef) string {
	if ref.Namespace == "" {
		return ref.Name
	}

	return ref.Namespace + "/" + ref.Name
}

// templateRefFromAnnotation is the reverse of templateRefAnnotation. It returns nil for a value
// that names nothing.
func templateRefFromAnnotation(value string) *ObjectRef {
	namespace, name, found := strings.Cut(value, "/")
	if !found {
		namespace, name = "", value
	}

	if name == "" {
		return nil
	}

	return &ObjectRef{Name: name, Namespace: namespace}
}

// convertTemplate returns the tasks entries a v1alpha1 Template converts to: one inline Task
// for each of its tasks, which must all run on the machine. For a Template that does not
// convert it returns the reason.
func convertTemplate(data string, funcs template.FuncMap) ([]infrav2.MachineTask, string) {
	conv, err := tinkconversion.ConvertTemplate(data, funcs)
	if err != nil {
		var nc tinkconversion.NotConvertibleError
		if errors.As(err, &nc) {
			return nil, nc.Reason
		}

		return nil, err.Error()
	}

	if len(conv.Tasks) == 0 {
		return nil, "it has no tasks"
	}

	if len(conv.Tasks) > maxTaskEntries {
		return nil, fmt.Sprintf("it has %d tasks, and tasks holds at most %d", len(conv.Tasks), maxTaskEntries)
	}

	names := taskEntryNames(conv)
	tasks := make([]infrav2.MachineTask, 0, len(conv.Tasks))

	for i, task := range conv.Tasks {
		if task.WorkerKey != machineWorkerKey {
			worker := task.Worker
			if task.WorkerKey != "" {
				worker = "{{." + task.WorkerKey + "}}"
			}

			return nil, fmt.Sprintf("its task %q runs on worker %q, and a machine's tasks run on the machine ({{.%s}})", task.Name, worker, machineWorkerKey)
		}

		spec := taskSpecToHub(task.Spec)
		tasks = append(tasks, infrav2.MachineTask{Name: names[i], TaskInline: &spec})
	}

	return tasks, ""
}

// taskEntryNames returns the names of the tasks entries of a converted Template, index-aligned
// with its tasks: each task's name made a DNS label, and made unique with a -<n> suffix.
func taskEntryNames(conv *tinkconversion.TemplateConversion) []string {
	names := make([]string, len(conv.Tasks))
	seen := map[string]bool{}

	for i, task := range conv.Tasks {
		base := strings.Trim(invalidEntryNameChars.ReplaceAllString(strings.ToLower(task.Name), "-"), "-")
		if len(base) > maxTaskEntryName {
			base = strings.TrimRight(base[:maxTaskEntryName], "-")
		}

		if base == "" {
			base = "task-" + strconv.Itoa(i)
		}

		name := base
		for n := 2; seen[name]; n++ {
			suffix := "-" + strconv.Itoa(n)
			name = strings.TrimRight(base[:min(len(base), maxTaskEntryName-len(suffix))], "-") + suffix
		}

		seen[name] = true
		names[i] = name
	}

	return names
}

// taskSpecToHub returns a Tinkerbell v1alpha2 Task spec as the inline Task of a tasks entry.
func taskSpecToHub(in tinkv2.TaskSpec) infrav2.TaskSpec {
	volumes := func(in []tinkv2.Volume) []infrav2.TaskVolume {
		if in == nil {
			return nil
		}

		out := make([]infrav2.TaskVolume, 0, len(in))
		for _, v := range in {
			out = append(out, infrav2.TaskVolume(v))
		}

		return out
	}

	out := infrav2.TaskSpec{Env: in.Env, Vars: in.Vars, Volumes: volumes(in.Volumes)}

	for _, a := range in.Actions {
		action := infrav2.TaskAction{
			Name:           a.Name,
			If:             a.If,
			Image:          a.Image,
			Command:        a.Command,
			Args:           a.Args,
			Env:            a.Env,
			Volumes:        volumes(a.Volumes),
			Namespaces:     infrav2.TaskNamespaces{Network: a.Namespaces.Network, PID: a.Namespaces.PID},
			TimeoutSeconds: a.TimeoutSeconds,
		}

		if a.Retries != nil {
			action.Retries = int(*a.Retries)
		}

		if a.Background != nil {
			action.Background = *a.Background
		}

		out.Actions = append(out.Actions, action)
	}

	return out
}

// ConvertClusterToHub converts a v1beta1 TinkerbellCluster to the hub version (v1beta2). funcs
// are the functions available to Tinkerbell v1alpha1 Templates, which a templateOverride is
// parsed with.
func ConvertClusterToHub(src *TinkerbellCluster, dst *infrav2.TinkerbellCluster, funcs template.FuncMap) error {
	dst.ObjectMeta = *src.ObjectMeta.DeepCopy()

	// Restore v1beta2-only fields stashed during a previous ConvertFrom.
	restored := &infrav2.TinkerbellCluster{}
	if _, err := unmarshalData(src, restored); err != nil {
		return err
	}

	dst.Spec.ControlPlaneEndpoint = src.Spec.ControlPlaneEndpoint
	dst.Spec.FailureDomains = restored.Spec.FailureDomains
	dst.Spec.NodeLabelSync = restored.Spec.NodeLabelSync

	var notTranslated string

	dst.Spec.Tasks, notTranslated = templateTasks(src.Spec.TemplateOverride, restored.Spec.Tasks, funcs)

	// The Template named by reference is the field's to say: an annotation read back from the
	// object and written again does not outlive the field.
	deleteAnnotations(dst, infrav2.AnnotationTemplateRef)

	if ref := src.Spec.TemplateOverrideRef; ref != nil && ref.Name != "" {
		setAnnotation(dst, infrav2.AnnotationTemplateRef, templateRefAnnotation(ref))
	}

	// Status — identical structure.
	dst.Status.Ready = src.Status.Ready
	dst.Status.Initialization = convertClusterInitToHub(src.Status.Initialization)
	dst.Status.Conditions = src.Status.Conditions
	dst.Status.FailureDomains = restored.Status.FailureDomains

	kept := stash{
		ImageLookupFormat:       src.Spec.ImageLookupFormat,
		ImageLookupBaseRegistry: src.Spec.ImageLookupBaseRegistry,
		ImageLookupOSDistro:     src.Spec.ImageLookupOSDistro,
		ImageLookupOSVersion:    src.Spec.ImageLookupOSVersion,
		TemplateOverride:        src.Spec.TemplateOverride,
	}
	if kept.TemplateOverride != "" {
		kept.TasksHash = hashTasks(dst.Spec.Tasks)
	}

	return writeStash(dst, kept, notTranslated)
}

// ConvertClusterFromHub converts from the hub version (v1beta2) to a v1beta1 TinkerbellCluster.
func ConvertClusterFromHub(dst *TinkerbellCluster, src *infrav2.TinkerbellCluster) error {
	dst.ObjectMeta = *src.ObjectMeta.DeepCopy()

	dst.Spec.ControlPlaneEndpoint = src.Spec.ControlPlaneEndpoint

	kept := readStash(src)
	dst.Spec.ImageLookupFormat = kept.ImageLookupFormat
	dst.Spec.ImageLookupBaseRegistry = kept.ImageLookupBaseRegistry
	dst.Spec.ImageLookupOSDistro = kept.ImageLookupOSDistro
	dst.Spec.ImageLookupOSVersion = kept.ImageLookupOSVersion

	// The Template the tasks were converted from, while they are still those tasks.
	if kept.TasksHash != "" && kept.TasksHash == hashTasks(src.Spec.Tasks) {
		dst.Spec.TemplateOverride = kept.TemplateOverride
	}

	if value, ok := src.Annotations[infrav2.AnnotationTemplateRef]; ok {
		dst.Spec.TemplateOverrideRef = templateRefFromAnnotation(value)

		deleteAnnotations(dst, infrav2.AnnotationTemplateRef)
	}

	// Status.
	dst.Status.Ready = src.Status.Ready
	dst.Status.Initialization = convertClusterInitFromHub(src.Status.Initialization)
	dst.Status.Conditions = src.Status.Conditions

	// Stash the full hub object so that v1beta2-only fields survive a round-trip.
	return marshalData(src, dst)
}

// machineConfigToHub converts the fields of a v1beta1 machine spec that a v1beta2 machine and
// a v1beta2 machine template share. restored is the v1beta2 form the v1beta1 object was
// converted from, empty when it was not. It returns what v1beta2 cannot represent, and why the
// spec's Template was not translated, if it was not.
func machineConfigToHub(src *TinkerbellMachineSpec, dst, restored *infrav2.TinkerbellMachineConfig, funcs template.FuncMap) (stash, string) {
	var notTranslated string

	dst.Tasks, notTranslated = templateTasks(src.TemplateOverride, restored.Tasks, funcs)
	dst.HardwareAffinity = convertHardwareAffinityToHub(src.HardwareAffinity)

	// v1beta2-only fields.
	dst.References = restored.References
	dst.Vars = restored.Vars
	dst.ReuseInstalledImage = restored.ReuseInstalledImage
	dst.AddressFromPool = restored.AddressFromPool
	dst.Deprovision = restored.Deprovision
	dst.Interruptible = restored.Interruptible

	kept := stash{
		ImageLookupFormat:       src.ImageLookupFormat,
		ImageLookupBaseRegistry: src.ImageLookupBaseRegistry,
		ImageLookupOSDistro:     src.ImageLookupOSDistro,
		ImageLookupOSVersion:    src.ImageLookupOSVersion,
		TemplateOverride:        src.TemplateOverride,
	}
	if kept.TemplateOverride != "" {
		kept.TasksHash = hashTasks(dst.Tasks)
	}

	// Boot options written through v1beta2 hold what their v1beta1 form does not, such as the
	// timeout of an operation: they are kept as they were while that form is unchanged.
	if equality.Semantic.DeepEqual(convertBootOptionsFromHub(restored.BootOptions), src.BootOptions) {
		dst.BootOptions = restored.BootOptions
	} else {
		dst.BootOptions = convertBootOptionsToHub(src.BootOptions)
	}

	if !equality.Semantic.DeepEqual(convertBootOptionsFromHub(dst.BootOptions), src.BootOptions) {
		kept.BootOptions = src.BootOptions.DeepCopy()
		kept.BootOptionsHash = hash(dst.BootOptions)
	}

	return kept, notTranslated
}

// machineConfigFromHub is the reverse of machineConfigToHub: kept is what the conversion from
// v1beta1 recorded.
func machineConfigFromHub(dst *TinkerbellMachineSpec, src *infrav2.TinkerbellMachineConfig, kept stash) {
	dst.ImageLookupFormat = kept.ImageLookupFormat
	dst.ImageLookupBaseRegistry = kept.ImageLookupBaseRegistry
	dst.ImageLookupOSDistro = kept.ImageLookupOSDistro
	dst.ImageLookupOSVersion = kept.ImageLookupOSVersion

	// The Template the tasks were converted from, while they are still those tasks. Tasks
	// written through v1beta2 have no v1beta1 form: they are stashed via marshalData.
	if kept.TasksHash != "" && kept.TasksHash == hashTasks(src.Tasks) {
		dst.TemplateOverride = kept.TemplateOverride
	}

	dst.HardwareAffinity = convertHardwareAffinityFromHub(src.HardwareAffinity)

	if kept.BootOptions != nil && kept.BootOptionsHash == hash(src.BootOptions) {
		dst.BootOptions = *kept.BootOptions.DeepCopy()
	} else {
		dst.BootOptions = convertBootOptionsFromHub(src.BootOptions)
	}
}

// ConvertMachineToHub converts a v1beta1 TinkerbellMachine to the hub version (v1beta2). funcs
// are the functions available to Tinkerbell v1alpha1 Templates, which a templateOverride is
// parsed with.
func ConvertMachineToHub(src *TinkerbellMachine, dst *infrav2.TinkerbellMachine, funcs template.FuncMap) error {
	dst.ObjectMeta = *src.ObjectMeta.DeepCopy()

	// Restore v1beta2-only fields stashed during a previous ConvertFrom.
	restored := &infrav2.TinkerbellMachine{}
	if _, err := unmarshalData(src, restored); err != nil {
		return err
	}

	kept, notTranslated := machineConfigToHub(&src.Spec, &dst.Spec.TinkerbellMachineConfig, &restored.Spec.TinkerbellMachineConfig, funcs)
	dst.Spec.HardwareName = src.Spec.HardwareName
	dst.Spec.ProviderID = src.Spec.ProviderID

	// Status — field rename: InstanceStatus → State.
	dst.Status.Ready = src.Status.Ready
	dst.Status.Initialization = convertMachineInitToHub(src.Status.Initialization)
	dst.Status.Addresses = src.Status.Addresses
	dst.Status.State = convertResourceStatusToHub(src.Status.InstanceStatus)
	dst.Status.TargetNamespace = src.Status.TargetNamespace
	dst.Status.Conditions = src.Status.Conditions
	dst.Status.ErrorReason = src.Status.ErrorReason
	dst.Status.ErrorMessage = src.Status.ErrorMessage
	dst.Status.ProvisioningAttempts = restored.Status.ProvisioningAttempts
	dst.Status.FailureDomain = restored.Status.FailureDomain
	dst.Status.Interruptible = restored.Status.Interruptible

	return writeStash(dst, kept, notTranslated)
}

// ConvertMachineFromHub converts from the hub version (v1beta2) to a v1beta1 TinkerbellMachine.
func ConvertMachineFromHub(dst *TinkerbellMachine, src *infrav2.TinkerbellMachine) error {
	dst.ObjectMeta = *src.ObjectMeta.DeepCopy()

	machineConfigFromHub(&dst.Spec, &src.Spec.TinkerbellMachineConfig, readStash(src))
	dst.Spec.HardwareName = src.Spec.HardwareName
	dst.Spec.ProviderID = src.Spec.ProviderID

	// Status — reverse rename: State → InstanceStatus.
	dst.Status.Ready = src.Status.Ready
	dst.Status.Initialization = convertMachineInitFromHub(src.Status.Initialization)
	dst.Status.Addresses = src.Status.Addresses
	dst.Status.InstanceStatus = convertResourceStatusFromHub(src.Status.State)
	dst.Status.TargetNamespace = src.Status.TargetNamespace
	dst.Status.Conditions = src.Status.Conditions
	dst.Status.ErrorReason = src.Status.ErrorReason
	dst.Status.ErrorMessage = src.Status.ErrorMessage

	// Stash the full hub object for lossless round-trip.
	return marshalData(src, dst)
}

// ConvertMachineTemplateToHub converts a v1beta1 TinkerbellMachineTemplate to the hub version
// (v1beta2). funcs are the functions available to Tinkerbell v1alpha1 Templates, which a
// templateOverride is parsed with.
func ConvertMachineTemplateToHub(src *TinkerbellMachineTemplate, dst *infrav2.TinkerbellMachineTemplate, funcs template.FuncMap) error {
	dst.ObjectMeta = *src.ObjectMeta.DeepCopy()

	// Restore v1beta2-only fields.
	restored := &infrav2.TinkerbellMachineTemplate{}
	if _, err := unmarshalData(src, restored); err != nil {
		return err
	}

	// In v1beta1, template spec is TinkerbellMachineSpec (includes HardwareName/ProviderID).
	// In v1beta2, it is TinkerbellMachineConfig (excludes them): they should never be set in
	// templates, and are kept in the stash.
	kept, notTranslated := machineConfigToHub(&src.Spec.Template.Spec, &dst.Spec.Template.Spec, &restored.Spec.Template.Spec, funcs)
	kept.HardwareName = src.Spec.Template.Spec.HardwareName
	kept.ProviderID = src.Spec.Template.Spec.ProviderID

	dst.Spec.Template.ObjectMeta = restored.Spec.Template.ObjectMeta
	// v1beta1 templates have no status.
	dst.Status = restored.Status

	return writeStash(dst, kept, notTranslated)
}

// ConvertMachineTemplateFromHub converts from the hub version (v1beta2) to a v1beta1 TinkerbellMachineTemplate.
func ConvertMachineTemplateFromHub(dst *TinkerbellMachineTemplate, src *infrav2.TinkerbellMachineTemplate) error {
	dst.ObjectMeta = *src.ObjectMeta.DeepCopy()

	// v1beta2 TinkerbellMachineConfig → v1beta1 TinkerbellMachineSpec.
	// spec.template.metadata is v1beta2-only — stashed via marshalData.
	kept := readStash(src)
	machineConfigFromHub(&dst.Spec.Template.Spec, &src.Spec.Template.Spec, kept)
	dst.Spec.Template.Spec.HardwareName = kept.HardwareName
	dst.Spec.Template.Spec.ProviderID = kept.ProviderID

	return marshalData(src, dst)
}

// --- helpers ---

func convertClusterInitToHub(in *TinkerbellClusterInitializationStatus) *infrav2.TinkerbellClusterInitializationStatus {
	if in == nil {
		return nil
	}
	return &infrav2.TinkerbellClusterInitializationStatus{Provisioned: in.Provisioned}
}

func convertClusterInitFromHub(in *infrav2.TinkerbellClusterInitializationStatus) *TinkerbellClusterInitializationStatus {
	if in == nil {
		return nil
	}
	return &TinkerbellClusterInitializationStatus{Provisioned: in.Provisioned}
}

func convertMachineInitToHub(in *TinkerbellMachineInitializationStatus) *infrav2.TinkerbellMachineInitializationStatus {
	if in == nil {
		return nil
	}
	return &infrav2.TinkerbellMachineInitializationStatus{Provisioned: in.Provisioned}
}

func convertMachineInitFromHub(in *infrav2.TinkerbellMachineInitializationStatus) *TinkerbellMachineInitializationStatus {
	if in == nil {
		return nil
	}
	return &TinkerbellMachineInitializationStatus{Provisioned: in.Provisioned}
}

func convertHardwareAffinityToHub(in *HardwareAffinity) *infrav2.HardwareAffinity {
	if in == nil {
		return nil
	}
	out := &infrav2.HardwareAffinity{}
	for _, r := range in.Required {
		out.Required = append(out.Required, infrav2.HardwareAffinityTerm{LabelSelector: r.LabelSelector})
	}
	for _, p := range in.Preferred {
		out.Preferred = append(out.Preferred, infrav2.WeightedHardwareAffinityTerm{
			Weight:               p.Weight,
			HardwareAffinityTerm: infrav2.HardwareAffinityTerm{LabelSelector: p.HardwareAffinityTerm.LabelSelector},
		})
	}
	return out
}

func convertHardwareAffinityFromHub(in *infrav2.HardwareAffinity) *HardwareAffinity {
	if in == nil {
		return nil
	}
	out := &HardwareAffinity{}
	for _, r := range in.Required {
		out.Required = append(out.Required, HardwareAffinityTerm{LabelSelector: r.LabelSelector})
	}
	for _, p := range in.Preferred {
		out.Preferred = append(out.Preferred, WeightedHardwareAffinityTerm{
			Weight:               p.Weight,
			HardwareAffinityTerm: HardwareAffinityTerm{LabelSelector: p.HardwareAffinityTerm.LabelSelector},
		})
	}
	return out
}

// convertBootOptionsToHub converts v1beta1 boot options, of Tinkerbell v1alpha1 BMC actions, to
// v1beta2 ones, of BMC operations. The "iso" boot mode is the earlier name of "isoboot". An
// action becomes an operation for each thing it does, in the order Rufio did them.
func convertBootOptionsToHub(in BootOptions) infrav2.BootOptions {
	out := infrav2.BootOptions{ISOURL: in.ISOURL}

	switch in.BootMode {
	case tinkv1.BootModeISO, tinkv1.BootModeIsoboot:
		out.BootMode = infrav2.BootModeIsoboot
	default:
		out.BootMode = infrav2.TaskBootMode(in.BootMode)
	}

	pre := bmcOperationsToHub(in.CustombootConfig.PreparingActions)
	post := bmcOperationsToHub(in.CustombootConfig.PostActions)

	if len(pre) > 0 || len(post) > 0 {
		out.Customboot = &infrav2.TaskCustomboot{PreOperations: pre, PostOperations: post}
	}

	return out
}

// convertBootOptionsFromHub is the reverse of convertBootOptionsToHub. The timeout of an
// operation has no v1beta1 field.
func convertBootOptionsFromHub(in infrav2.BootOptions) BootOptions {
	out := BootOptions{ISOURL: in.ISOURL, BootMode: tinkv1.BootMode(in.BootMode)}

	if in.Customboot != nil {
		out.CustombootConfig = tinkv1.CustombootConfig{
			PreparingActions: bmcActionsFromHub(in.Customboot.PreOperations),
			PostActions:      bmcActionsFromHub(in.Customboot.PostOperations),
		}
	}

	return out
}

func bmcOperationsToHub(in []rufiov1.Action) []infrav2.BMCOperations {
	var out []infrav2.BMCOperations

	for _, a := range in {
		if a.PowerAction != nil {
			power := infrav2.BMCPowerAction(*a.PowerAction)
			out = append(out, infrav2.BMCOperations{PowerAction: &power})
		}

		if o := a.OneTimeBootDeviceAction; o != nil && len(o.Devices) > 0 {
			out = append(out, infrav2.BMCOperations{
				BootDevice: &infrav2.BMCBootDeviceConfig{Name: infrav2.BMCBootDevice(o.Devices[0]), EFIBoot: o.EFIBoot},
			})
		}

		if b := a.BootDevice; b != nil {
			out = append(out, infrav2.BMCOperations{
				BootDevice: &infrav2.BMCBootDeviceConfig{Name: infrav2.BMCBootDevice(b.Device), Persistent: b.Persistent, EFIBoot: b.EFIBoot},
			})
		}

		if v := a.VirtualMediaAction; v != nil {
			out = append(out, infrav2.BMCOperations{
				VirtualMediaAction: &infrav2.BMCVirtualMediaAction{MediaURL: v.MediaURL, Kind: infrav2.BMCVirtualMediaKind(v.Kind)},
			})
		}

		if n := a.NetworkBootConfig; n != nil {
			out = append(out, infrav2.BMCOperations{
				NetworkBootConfig: &infrav2.BMCNetworkBootConfig{
					HTTPBootEnabled: n.HTTPBootEnabled,
					PXEBootEnabled:  n.PXEBootEnabled,
					HTTPBootURL:     n.HTTPBootURL,
					HTTPBootTLSMode: n.HTTPBootTLSMode,
				},
			})
		}

		for _, sb := range secureBootToHub(a.SecureBoot) {
			out = append(out, infrav2.BMCOperations{SecureBoot: sb})
		}
	}

	return out
}

// secureBootToHub converts a v1alpha1 Secure Boot action to the operations that do the same, one
// for each thing the action changes. The v1alpha1 allowCustomKeys is the key policy, and its
// resetKeys and databaseResetKeys are a reset of every key database and of one.
func secureBootToHub(in *rufiov1.SecureBootAction) []*infrav2.BMCSecureBootOperation {
	if in == nil {
		return nil
	}

	var out []*infrav2.BMCSecureBootOperation

	if in.Enable != nil {
		out = append(out, &infrav2.BMCSecureBootOperation{Enabled: ptr.To(*in.Enable)})
	}

	if in.AllowCustomKeys != nil {
		policy := infrav2.SecureBootPolicyStandard
		if *in.AllowCustomKeys {
			policy = infrav2.SecureBootPolicyCustom
		}

		out = append(out, &infrav2.BMCSecureBootOperation{Policy: policy})
	}

	if r := in.ResetKeys; r != nil {
		out = append(out, &infrav2.BMCSecureBootOperation{ResetKeys: &infrav2.BMCSecureBootResetKeys{ResetType: r.ResetType}})
	}

	if d := in.DatabaseResetKeys; d != nil {
		out = append(out, &infrav2.BMCSecureBootOperation{
			ResetKeys: &infrav2.BMCSecureBootResetKeys{Database: d.Database, ResetType: d.ResetType},
		})
	}

	if c := in.CertificateImport; c != nil {
		out = append(out, &infrav2.BMCSecureBootOperation{CertificateImport: &infrav2.BMCSecureBootCertificateImport{
			Database: c.Database,
			CertificatePEMConfigMapRef: infrav2.BMCConfigMapKeyReference{
				Name: c.CertificatePEMConfigMapRef.Name,
				Key:  c.CertificatePEMConfigMapRef.Key,
			},
		}})
	}

	return out
}

// secureBootFromHub is the reverse of secureBootToHub, for one operation.
func secureBootFromHub(in *infrav2.BMCSecureBootOperation) *rufiov1.SecureBootAction {
	out := &rufiov1.SecureBootAction{}

	if in.Enabled != nil {
		out.Enable = ptr.To(*in.Enabled)
	}

	switch in.Policy {
	case infrav2.SecureBootPolicyCustom:
		out.AllowCustomKeys = ptr.To(true)
	case infrav2.SecureBootPolicyStandard:
		out.AllowCustomKeys = ptr.To(false)
	}

	if r := in.ResetKeys; r != nil {
		if r.Database == "" {
			out.ResetKeys = &rufiov1.SecureBootResetKeysAction{ResetType: r.ResetType}
		} else {
			out.DatabaseResetKeys = &rufiov1.SecureBootDatabaseResetKeysAction{Database: r.Database, ResetType: r.ResetType}
		}
	}

	if c := in.CertificateImport; c != nil {
		out.CertificateImport = &rufiov1.SecureBootCertificateImportAction{
			Database: c.Database,
			CertificatePEMConfigMapRef: rufiov1.ConfigMapKeyReference{
				Name: c.CertificatePEMConfigMapRef.Name,
				Key:  c.CertificatePEMConfigMapRef.Key,
			},
		}
	}

	return out
}

func bmcActionsFromHub(in []infrav2.BMCOperations) []rufiov1.Action {
	var out []rufiov1.Action

	for _, op := range in {
		action := rufiov1.Action{}

		if op.PowerAction != nil {
			power := rufiov1.PowerAction(*op.PowerAction)
			action.PowerAction = &power
		}

		if d := op.BootDevice; d != nil {
			action.BootDevice = &rufiov1.BootDeviceConfig{Device: rufiov1.BootDevice(d.Name), Persistent: d.Persistent, EFIBoot: d.EFIBoot}
		}

		if v := op.VirtualMediaAction; v != nil {
			action.VirtualMediaAction = &rufiov1.VirtualMediaAction{MediaURL: v.MediaURL, Kind: rufiov1.VirtualMediaKind(v.Kind)}
		}

		if n := op.NetworkBootConfig; n != nil {
			action.NetworkBootConfig = &rufiov1.NetworkBootConfig{
				HTTPBootEnabled: n.HTTPBootEnabled,
				PXEBootEnabled:  n.PXEBootEnabled,
				HTTPBootURL:     n.HTTPBootURL,
				HTTPBootTLSMode: n.HTTPBootTLSMode,
			}
		}

		if op.SecureBoot != nil {
			action.SecureBoot = secureBootFromHub(op.SecureBoot)
		}

		out = append(out, action)
	}

	return out
}

func convertResourceStatusToHub(in *TinkerbellResourceStatus) *infrav2.TinkerbellResourceStatus {
	if in == nil {
		return nil
	}
	out := infrav2.TinkerbellResourceStatus(*in)
	return &out
}

func convertResourceStatusFromHub(in *infrav2.TinkerbellResourceStatus) *TinkerbellResourceStatus {
	if in == nil {
		return nil
	}
	out := TinkerbellResourceStatus(*in)
	return &out
}
