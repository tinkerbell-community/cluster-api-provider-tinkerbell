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

package conversion //nolint:testpackage // tests the unexported template functions

import (
	"testing"

	infrastructurev1beta1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta1"
	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// helperTemplate is a Tinkerbell v1alpha1 Template that calls a Tinkerbell template helper and
// a Sprig function, as the templates CAPT documented did.
const helperTemplate = `version: "0.1"
name: install
global_timeout: 600
tasks:
  - name: "install"
    worker: "{{.device_1}}"
    actions:
      - name: "write file"
        image: quay.io/tinkerbell/actions/writefile:latest
        timeout: 90
        environment:
          DEST_DISK: {{ formatPartition ( index .Hardware.Disks 0 ) 1 }}
          FS_TYPE: {{ "EXT4" | lower }}
`

// The converters parse a v1beta1 templateOverride with the functions Tinkerbell renders
// Templates with: without them, a Template that calls one would not parse, and would be
// reported as having no v1alpha2 form.
func TestTemplateFuncsParseTinkerbellTemplates(t *testing.T) {
	t.Parallel()

	spoke := &infrastructurev1beta1.TinkerbellMachine{}
	spoke.Spec.TemplateOverride = helperTemplate

	hub := &infrastructurev1.TinkerbellMachine{}
	if err := infrastructurev1beta1.ConvertMachineToHub(spoke, hub, templateFuncs); err != nil {
		t.Fatalf("ConvertMachineToHub: %v", err)
	}

	if reason, ok := hub.Annotations[infrastructurev1.AnnotationNotTranslated]; ok {
		t.Fatalf("the template was not translated: %s", reason)
	}

	if len(hub.Spec.Tasks) != 1 || hub.Spec.Tasks[0].TaskInline == nil {
		t.Fatalf("want one inline Task, got %+v", hub.Spec.Tasks)
	}

	env := hub.Spec.Tasks[0].TaskInline.Actions[0].Env
	if got, want := env["DEST_DISK"], "{{formatPartition ((index .hardware.spec.storageDevices 0).name) 1}}"; got != want {
		t.Errorf("DEST_DISK: got %q, want %q", got, want)
	}

	// Without the functions the same Template does not parse.
	bare := &infrastructurev1.TinkerbellMachine{}
	if err := infrastructurev1beta1.ConvertMachineToHub(spoke, bare, nil); err != nil {
		t.Fatalf("ConvertMachineToHub: %v", err)
	}

	if _, ok := bare.Annotations[infrastructurev1.AnnotationNotTranslated]; !ok {
		t.Errorf("a Template calling an unknown function converted: %+v", bare.Spec.Tasks)
	}
}
