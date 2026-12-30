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
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	rufiov1 "github.com/tinkerbell/tinkerbell/api/v1alpha1/bmc"
	tinkv1 "github.com/tinkerbell/tinkerbell/api/v1alpha1/tinkerbell"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	infrav2 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// installTemplate is a Tinkerbell v1alpha1 Template as CAPT's documentation had them: two tasks
// on the machine, written with v1alpha1 template data.
const installTemplate = `version: "0.1"
name: install
global_timeout: 6000
tasks:
  - name: "OS Installation"
    worker: "{{.device_1}}"
    volumes:
      - /dev:/dev
    actions:
      - name: "stream image"
        image: quay.io/tinkerbell/actions/image2disk:latest
        timeout: 600
        environment:
          DEST_DISK: {{ index .Hardware.Disks 0 }}
          IMG_URL: "http://example.com/{{.device_1}}.raw.gz"
  - name: "reboot"
    worker: "{{.device_1}}"
    actions:
      - name: "kexec"
        image: quay.io/tinkerbell/actions/kexec:latest
        timeout: 90
        pid: host
`

// otherWorkerTemplate has a task that runs on another machine than the one being provisioned.
const otherWorkerTemplate = `version: "0.1"
name: install
tasks:
  - name: "install"
    worker: "{{.device_2}}"
    actions:
      - name: "a"
        image: alpine
        timeout: 60
`

func machineToHub(t *testing.T, spoke *TinkerbellMachine) *infrav2.TinkerbellMachine {
	t.Helper()

	hub := &infrav2.TinkerbellMachine{}
	if err := ConvertMachineToHub(spoke, hub, testFuncs); err != nil {
		t.Fatalf("ConvertMachineToHub: %v", err)
	}

	return hub
}

func machineFromHub(t *testing.T, hub *infrav2.TinkerbellMachine) *TinkerbellMachine {
	t.Helper()

	spoke := &TinkerbellMachine{}
	if err := ConvertMachineFromHub(spoke, hub); err != nil {
		t.Fatalf("ConvertMachineFromHub: %v", err)
	}

	return spoke
}

// A v1beta1 templateOverride is a Tinkerbell v1alpha1 Template. v1beta2 has no Template: the
// conversion gives the v1beta2 object the inline Tasks the Template converts to, in Tinkerbell
// v1alpha2 terms, and the object reads back through v1beta1 with the Template it was written with.
func TestTemplateOverrideConvertsToTasks(t *testing.T) {
	t.Parallel()

	spoke := &TinkerbellMachine{ObjectMeta: metav1.ObjectMeta{Name: "m"}}
	spoke.Spec.TemplateOverride = installTemplate

	hub := machineToHub(t, spoke)

	if reason, ok := hub.Annotations[infrav2.AnnotationNotTranslated]; ok {
		t.Fatalf("the template converts, yet the object says it does not: %s", reason)
	}

	if len(hub.Spec.Tasks) != 2 {
		t.Fatalf("want 2 tasks, got %d: %+v", len(hub.Spec.Tasks), hub.Spec.Tasks)
	}

	// Entry names are DNS labels made from the template's task names.
	if got := []string{hub.Spec.Tasks[0].Name, hub.Spec.Tasks[1].Name}; !cmp.Equal(got, []string{"os-installation", "reboot"}) {
		t.Errorf("entry names: %v", got)
	}

	install := hub.Spec.Tasks[0].TaskInline
	if install == nil || len(install.Actions) != 1 {
		t.Fatalf("the first entry is an inline Task with one action: %+v", hub.Spec.Tasks[0])
	}

	if diff := cmp.Diff([]infrav2.TaskVolume{"/dev:/dev"}, install.Volumes); diff != "" {
		t.Errorf("volumes (-want +got):\n%s", diff)
	}

	action := install.Actions[0]
	if action.Name != "stream image" || action.Image != "quay.io/tinkerbell/actions/image2disk:latest" {
		t.Errorf("action: %+v", action)
	}

	if action.TimeoutSeconds == nil || *action.TimeoutSeconds != 600 {
		t.Errorf("action timeout: %v", action.TimeoutSeconds)
	}

	// v1alpha1 template data is rewritten to its v1alpha2 form.
	if got, want := action.Env["DEST_DISK"], "{{(index .hardware.spec.storageDevices 0).name}}"; got != want {
		t.Errorf("DEST_DISK: got %q, want %q", got, want)
	}

	if got, want := action.Env["IMG_URL"], "http://example.com/{{.workflow.spec.vars.device_1}}.raw.gz"; got != want {
		t.Errorf("IMG_URL: got %q, want %q", got, want)
	}

	if got := hub.Spec.Tasks[1].TaskInline.Actions[0].Namespaces.PID; got != "host" {
		t.Errorf("pid namespace of the second task's action: %q", got)
	}

	// Read back through v1beta1, the object has its Template, and no tasks: v1beta1 has none.
	back := machineFromHub(t, hub)
	if back.Spec.TemplateOverride != installTemplate {
		t.Errorf("the template does not read back:\n%s", back.Spec.TemplateOverride)
	}

	// Written again unchanged, it converts to the same tasks.
	again := machineToHub(t, back)
	if diff := cmp.Diff(hub.Spec.Tasks, again.Spec.Tasks); diff != "" {
		t.Errorf("tasks after a v1beta1 round trip (-want +got):\n%s", diff)
	}
}

// Tasks changed through v1beta2 are no longer the Template: v1beta1 then shows none, and a
// v1beta1 write that leaves it so keeps the tasks.
func TestTemplateOverrideIsDroppedWhenTasksChange(t *testing.T) {
	t.Parallel()

	spoke := &TinkerbellMachine{}
	spoke.Spec.TemplateOverride = installTemplate

	hub := machineToHub(t, spoke)
	hub.Spec.Tasks = hub.Spec.Tasks[:1]

	back := machineFromHub(t, hub)
	if back.Spec.TemplateOverride != "" {
		t.Fatalf("the template no longer says what the machine runs, yet reads back:\n%s", back.Spec.TemplateOverride)
	}

	again := machineToHub(t, back)
	if diff := cmp.Diff(hub.Spec.Tasks, again.Spec.Tasks); diff != "" {
		t.Errorf("tasks after a v1beta1 round trip (-want +got):\n%s", diff)
	}

	if _, ok := again.Annotations[infrav2.AnnotationV1Beta1]; ok {
		t.Errorf("the stale template is still kept: %s", again.Annotations[infrav2.AnnotationV1Beta1])
	}

	// Setting a template through v1beta1 replaces the tasks: it is what v1beta1 says.
	back.Spec.TemplateOverride = installTemplate

	if got := machineToHub(t, back).Spec.Tasks; len(got) != 2 {
		t.Errorf("want the template's 2 tasks, got %d", len(got))
	}
}

// A Template with no Tinkerbell v1alpha2 form does not fail the conversion: the v1beta2 object
// has no tasks and says why, and the object still reads back through v1beta1 as written.
func TestTemplateOverrideNotTranslated(t *testing.T) {
	t.Parallel()

	var many strings.Builder

	many.WriteString("version: \"0.1\"\nname: many\ntasks:\n")

	for i := range maxTaskEntries + 1 {
		fmt.Fprintf(&many, "  - name: \"t%d\"\n    worker: \"{{.device_1}}\"\n    actions:\n      - name: a\n        image: alpine\n        timeout: 1\n", i)
	}

	for _, tt := range []struct {
		name, data, want string
	}{
		{name: "not YAML", data: "tasks: [", want: "templateOverride has no Tinkerbell v1alpha2 form"},
		{name: "no tasks", data: "version: \"0.1\"\nname: empty\ntasks: []\n", want: "it has no tasks"},
		{name: "a task on another worker", data: otherWorkerTemplate, want: `runs on worker "{{.device_2}}"`},
		{name: "more tasks than tasks holds", data: many.String(), want: "at most 32"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			spoke := &TinkerbellMachine{}
			spoke.Spec.TemplateOverride = tt.data

			hub := machineToHub(t, spoke)

			if len(hub.Spec.Tasks) != 0 {
				t.Errorf("want no tasks, got %+v", hub.Spec.Tasks)
			}

			if reason := hub.Annotations[infrav2.AnnotationNotTranslated]; !strings.Contains(reason, tt.want) {
				t.Errorf("reason %q does not contain %q", reason, tt.want)
			}

			if back := machineFromHub(t, hub); back.Spec.TemplateOverride != tt.data {
				t.Errorf("the template does not read back: %q", back.Spec.TemplateOverride)
			}
		})
	}

	t.Run("the reason goes when the template does", func(t *testing.T) {
		t.Parallel()

		spoke := &TinkerbellMachine{}
		spoke.Spec.TemplateOverride = otherWorkerTemplate

		back := machineFromHub(t, machineToHub(t, spoke))
		back.Spec.TemplateOverride = installTemplate

		hub := machineToHub(t, back)
		if reason, ok := hub.Annotations[infrav2.AnnotationNotTranslated]; ok {
			t.Errorf("the reason outlived the template: %s", reason)
		}
	})
}

// A machine template converts like a machine, and keeps the hardwareName and providerID that
// v1beta2 templates have no field for.
func TestMachineTemplateTemplateOverride(t *testing.T) {
	t.Parallel()

	spoke := &TinkerbellMachineTemplate{}
	spoke.Spec.Template.Spec.TemplateOverride = installTemplate
	spoke.Spec.Template.Spec.HardwareName = "hw"
	spoke.Spec.Template.Spec.ProviderID = "tinkerbell://ns/hw"

	hub := &infrav2.TinkerbellMachineTemplate{}
	if err := ConvertMachineTemplateToHub(spoke, hub, testFuncs); err != nil {
		t.Fatalf("ConvertMachineTemplateToHub: %v", err)
	}

	if len(hub.Spec.Template.Spec.Tasks) != 2 {
		t.Fatalf("want 2 tasks, got %+v", hub.Spec.Template.Spec.Tasks)
	}

	back := &TinkerbellMachineTemplate{}
	if err := ConvertMachineTemplateFromHub(back, hub); err != nil {
		t.Fatalf("ConvertMachineTemplateFromHub: %v", err)
	}

	if diff := cmp.Diff(spoke.Spec, back.Spec); diff != "" {
		t.Errorf("spec after a round trip (-want +got):\n%s", diff)
	}
}

// A cluster's templateOverrideRef names a Template object, which a conversion does not read:
// the v1beta2 cluster carries the reference in an annotation, for the controller.
func TestClusterTemplateOverrideRef(t *testing.T) {
	t.Parallel()

	toHub := func(t *testing.T, spoke *TinkerbellCluster) *infrav2.TinkerbellCluster {
		t.Helper()

		hub := &infrav2.TinkerbellCluster{}
		if err := ConvertClusterToHub(spoke, hub, testFuncs); err != nil {
			t.Fatalf("ConvertClusterToHub: %v", err)
		}

		return hub
	}

	fromHub := func(t *testing.T, hub *infrav2.TinkerbellCluster) *TinkerbellCluster {
		t.Helper()

		spoke := &TinkerbellCluster{}
		if err := ConvertClusterFromHub(spoke, hub); err != nil {
			t.Fatalf("ConvertClusterFromHub: %v", err)
		}

		return spoke
	}

	for _, tt := range []struct {
		name string
		ref  ObjectRef
		want string
	}{
		{name: "name", ref: ObjectRef{Name: "install"}, want: "install"},
		{name: "namespace and name", ref: ObjectRef{Name: "install", Namespace: "tink"}, want: "tink/install"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			spoke := &TinkerbellCluster{}
			spoke.Spec.TemplateOverrideRef = &tt.ref

			hub := toHub(t, spoke)

			if got := hub.Annotations[infrav2.AnnotationTemplateRef]; got != tt.want {
				t.Errorf("annotation: got %q, want %q", got, tt.want)
			}

			if len(hub.Spec.Tasks) != 0 {
				t.Errorf("a reference converts to no tasks: %+v", hub.Spec.Tasks)
			}

			if _, ok := hub.Annotations[infrav2.AnnotationNotTranslated]; ok {
				t.Errorf("a reference is not a template without a v1alpha2 form")
			}

			back := fromHub(t, hub)
			if diff := cmp.Diff(&tt.ref, back.Spec.TemplateOverrideRef); diff != "" {
				t.Errorf("reference after a round trip (-want +got):\n%s", diff)
			}

			if _, ok := back.Annotations[infrav2.AnnotationTemplateRef]; ok {
				t.Errorf("v1beta1 has the field: the annotation is not shown next to it")
			}

			// Removed through v1beta1, the reference is gone from the v1beta2 object.
			back.Spec.TemplateOverrideRef = nil

			if got, ok := toHub(t, back).Annotations[infrav2.AnnotationTemplateRef]; ok {
				t.Errorf("the annotation outlived the field: %q", got)
			}
		})
	}

	t.Run("an inline template wins over a reference, as it always did", func(t *testing.T) {
		t.Parallel()

		spoke := &TinkerbellCluster{}
		spoke.Spec.TemplateOverride = installTemplate
		spoke.Spec.TemplateOverrideRef = &ObjectRef{Name: "other"}

		hub := toHub(t, spoke)
		if len(hub.Spec.Tasks) != 2 {
			t.Errorf("want the inline template's 2 tasks, got %+v", hub.Spec.Tasks)
		}

		if diff := cmp.Diff(spoke.Spec, fromHub(t, hub).Spec); diff != "" {
			t.Errorf("spec after a round trip (-want +got):\n%s", diff)
		}
	})
}

// v1beta1 boot options are in Tinkerbell v1alpha1 terms: BMC actions. v1beta2 has BMC operations,
// each of which does one thing. The CRD lets an action do one thing too, which the Go type does
// not say: an action that does several converts to an operation for each.
func TestBootOptionsConvertToOperations(t *testing.T) {
	t.Parallel()

	spoke := &TinkerbellMachine{}
	spoke.Spec.BootOptions = BootOptions{
		BootMode: tinkv1.BootModeCustomboot,
		CustombootConfig: tinkv1.CustombootConfig{
			PreparingActions: []rufiov1.Action{
				{PowerAction: ptr.To(rufiov1.PowerHardOff)},
				{
					// One action that does two things becomes two operations.
					VirtualMediaAction: &rufiov1.VirtualMediaAction{MediaURL: "http://example.com/a.iso", Kind: rufiov1.VirtualMediaCD},
					BootDevice:         &rufiov1.BootDeviceConfig{Device: rufiov1.CDROM, EFIBoot: true},
				},
				{PowerAction: ptr.To(rufiov1.PowerOn)},
			},
			PostActions: []rufiov1.Action{
				{VirtualMediaAction: &rufiov1.VirtualMediaAction{Kind: rufiov1.VirtualMediaCD}},
			},
		},
	}

	hub := machineToHub(t, spoke)

	want := infrav2.BootOptions{
		BootMode: infrav2.BootModeCustomboot,
		Customboot: &infrav2.TaskCustomboot{
			PreOperations: []infrav2.BMCOperations{
				{PowerAction: ptr.To(infrav2.PowerActionHardOff)},
				{BootDevice: &infrav2.BMCBootDeviceConfig{Name: "cdrom", EFIBoot: true}},
				{VirtualMediaAction: &infrav2.BMCVirtualMediaAction{MediaURL: "http://example.com/a.iso", Kind: "CD"}},
				{PowerAction: ptr.To(infrav2.PowerActionOn)},
			},
			PostOperations: []infrav2.BMCOperations{
				{VirtualMediaAction: &infrav2.BMCVirtualMediaAction{Kind: "CD"}},
			},
		},
	}
	if diff := cmp.Diff(want, hub.Spec.BootOptions); diff != "" {
		t.Errorf("boot options (-want +got):\n%s", diff)
	}

	// Two operations do not convert back to the one action they came from: the v1beta1 form
	// is kept, and read back.
	if diff := cmp.Diff(spoke.Spec.BootOptions, machineFromHub(t, hub).Spec.BootOptions); diff != "" {
		t.Errorf("boot options after a round trip (-want +got):\n%s", diff)
	}

	// Changed through v1beta2, the boot options read back as what they now are.
	hub.Spec.BootOptions.Customboot.PostOperations = nil

	back := machineFromHub(t, hub)
	if len(back.Spec.BootOptions.CustombootConfig.PostActions) != 0 {
		t.Errorf("post actions removed through v1beta2 read back: %+v", back.Spec.BootOptions.CustombootConfig.PostActions)
	}

	if got := len(back.Spec.BootOptions.CustombootConfig.PreparingActions); got != 4 {
		t.Errorf("want the 4 operations as 4 actions, got %d", got)
	}
}

// A v1alpha1 Secure Boot action is one or more v1beta2 secureBoot operations, and reads back.
func TestBootOptionsSecureBoot(t *testing.T) {
	t.Parallel()

	certificate := rufiov1.ConfigMapKeyReference{Name: "db-cert", Key: "cert.pem"}

	spoke := &TinkerbellMachine{}
	spoke.Spec.BootOptions = BootOptions{
		BootMode: tinkv1.BootModeCustomboot,
		CustombootConfig: tinkv1.CustombootConfig{
			PreparingActions: []rufiov1.Action{
				{SecureBoot: &rufiov1.SecureBootAction{AllowCustomKeys: ptr.To(true)}},
				{SecureBoot: &rufiov1.SecureBootAction{ResetKeys: &rufiov1.SecureBootResetKeysAction{ResetType: "DeleteAllKeys"}}},
				{SecureBoot: &rufiov1.SecureBootAction{
					DatabaseResetKeys: &rufiov1.SecureBootDatabaseResetKeysAction{Database: "dbx", ResetType: "ResetAllKeysToDefault"},
				}},
				{SecureBoot: &rufiov1.SecureBootAction{
					CertificateImport: &rufiov1.SecureBootCertificateImportAction{Database: "db", CertificatePEMConfigMapRef: certificate},
				}},
				{SecureBoot: &rufiov1.SecureBootAction{Enable: ptr.To(true)}},
			},
			PostActions: []rufiov1.Action{
				{SecureBoot: &rufiov1.SecureBootAction{AllowCustomKeys: ptr.To(false)}},
			},
		},
	}

	hub := machineToHub(t, spoke)

	want := infrav2.BootOptions{
		BootMode: infrav2.BootModeCustomboot,
		Customboot: &infrav2.TaskCustomboot{
			PreOperations: []infrav2.BMCOperations{
				{SecureBoot: &infrav2.BMCSecureBootOperation{Policy: infrav2.SecureBootPolicyCustom}},
				{SecureBoot: &infrav2.BMCSecureBootOperation{ResetKeys: &infrav2.BMCSecureBootResetKeys{ResetType: "DeleteAllKeys"}}},
				{SecureBoot: &infrav2.BMCSecureBootOperation{
					ResetKeys: &infrav2.BMCSecureBootResetKeys{Database: "dbx", ResetType: "ResetAllKeysToDefault"},
				}},
				{SecureBoot: &infrav2.BMCSecureBootOperation{CertificateImport: &infrav2.BMCSecureBootCertificateImport{
					Database:                   "db",
					CertificatePEMConfigMapRef: infrav2.BMCConfigMapKeyReference{Name: "db-cert", Key: "cert.pem"},
				}}},
				{SecureBoot: &infrav2.BMCSecureBootOperation{Enabled: ptr.To(true)}},
			},
			PostOperations: []infrav2.BMCOperations{
				{SecureBoot: &infrav2.BMCSecureBootOperation{Policy: infrav2.SecureBootPolicyStandard}},
			},
		},
	}
	if diff := cmp.Diff(want, hub.Spec.BootOptions); diff != "" {
		t.Errorf("boot options (-want +got):\n%s", diff)
	}

	// Without the kept v1beta1 form, each operation converts back to the action it came from.
	delete(hub.Annotations, infrav2.AnnotationV1Beta1)

	if diff := cmp.Diff(spoke.Spec.BootOptions, machineFromHub(t, hub).Spec.BootOptions); diff != "" {
		t.Errorf("boot options read back (-want +got):\n%s", diff)
	}
}

func TestBootOptionsISOAlias(t *testing.T) {
	t.Parallel()

	for _, mode := range []tinkv1.BootMode{tinkv1.BootModeISO, tinkv1.BootModeIsoboot} {
		spoke := &TinkerbellMachine{}
		spoke.Spec.BootOptions = BootOptions{BootMode: mode, ISOURL: "http://example.com/hook.iso"}

		hub := machineToHub(t, spoke)

		want := infrav2.BootOptions{BootMode: infrav2.BootModeIsoboot, ISOURL: "http://example.com/hook.iso"}
		if diff := cmp.Diff(want, hub.Spec.BootOptions); diff != "" {
			t.Errorf("%s (-want +got):\n%s", mode, diff)
		}

		if got := machineFromHub(t, hub).Spec.BootOptions.BootMode; got != mode {
			t.Errorf("boot mode %q reads back as %q", mode, got)
		}
	}
}

// What v1beta2 boot options hold and v1beta1 has no field for, the timeout of an operation,
// survives a write through v1beta1 that leaves the boot options alone.
func TestBootOptionsWrittenThroughV1Beta2SurviveRoundTrip(t *testing.T) {
	t.Parallel()

	hub := &infrav2.TinkerbellMachine{}
	hub.Spec.BootOptions = infrav2.BootOptions{
		BootMode: infrav2.BootModeCustomboot,
		Customboot: &infrav2.TaskCustomboot{
			PreOperations: []infrav2.BMCOperations{{PowerAction: ptr.To(infrav2.PowerActionHardOff), TimeoutSeconds: 30}},
		},
	}

	spoke := machineFromHub(t, hub)

	if diff := cmp.Diff(hub.Spec.BootOptions, machineToHub(t, spoke).Spec.BootOptions); diff != "" {
		t.Errorf("boot options after a v1beta1 round trip (-want +got):\n%s", diff)
	}

	// Changed through v1beta1, they are what v1beta1 says.
	spoke.Spec.BootOptions.CustombootConfig.PreparingActions[0].PowerAction = ptr.To(rufiov1.PowerOn)

	got := machineToHub(t, spoke).Spec.BootOptions.Customboot.PreOperations
	if len(got) != 1 || got[0].PowerAction == nil || *got[0].PowerAction != infrav2.PowerActionOn || got[0].TimeoutSeconds != 0 {
		t.Errorf("boot options changed through v1beta1: %+v", got)
	}
}
