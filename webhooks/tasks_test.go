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

package webhooks //nolint:testpackage // tests unexported validation helpers

import (
	"context"
	"testing"

	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	infrav1beta1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta1"
	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// inline is a tasks entry named "a" with an inline Task.
func inline() infrastructurev1.MachineTask {
	return infrastructurev1.MachineTask{
		Name:       "a",
		TaskInline: &infrastructurev1.TaskSpec{Actions: []infrastructurev1.TaskAction{{Name: "a", Image: "alpine"}}},
	}
}

func ref(name string) infrastructurev1.MachineTask {
	return infrastructurev1.MachineTask{Name: name, TaskRef: &infrastructurev1.TaskRef{Name: "shared"}}
}

func errorTypes(errs field.ErrorList) []field.ErrorType {
	types := make([]field.ErrorType, 0, len(errs))
	for _, err := range errs {
		types = append(types, err.Type)
	}

	return types
}

func Test_validateSource(t *testing.T) {
	t.Parallel()

	both := inline()
	both.TaskRef = &infrastructurev1.TaskRef{Name: "shared"}

	withRefs := inline()
	withRefs.TaskInline.References = map[string]infrastructurev1.TaskReference{"secret": {Name: "s", Resource: "secrets", Version: "v1"}}

	for _, tt := range []struct {
		name  string
		tasks []infrastructurev1.MachineTask
		want  []field.ErrorType
	}{
		{name: "no source"},
		{name: "tasks only", tasks: []infrastructurev1.MachineTask{inline(), ref("b")}},
		{
			name:  "entry with both taskRef and taskInline",
			tasks: []infrastructurev1.MachineTask{both},
			want:  []field.ErrorType{field.ErrorTypeInvalid},
		},
		{
			name:  "entry with neither",
			tasks: []infrastructurev1.MachineTask{{Name: "a"}},
			want:  []field.ErrorType{field.ErrorTypeInvalid},
		},
		{
			// A Task's references read other objects with the access Tinkerbell's Policy gives
			// Tasks; CAPT must not create them for whoever can write a machine.
			name:  "inline task with references",
			tasks: []infrastructurev1.MachineTask{withRefs},
			want:  []field.ErrorType{field.ErrorTypeForbidden},
		},
		{
			name:  "reference without a name",
			tasks: []infrastructurev1.MachineTask{{Name: "a", TaskRef: &infrastructurev1.TaskRef{}}},
			want:  []field.ErrorType{field.ErrorTypeRequired},
		},
		{
			name:  "duplicate names",
			tasks: []infrastructurev1.MachineTask{inline(), ref("a")},
			want:  []field.ErrorType{field.ErrorTypeDuplicate},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			errs := validateSource(field.NewPath("spec"), tt.tasks)
			if len(tt.want) == 0 {
				g.Expect(errs).To(BeEmpty())

				return
			}

			g.Expect(errorTypes(errs)).To(Equal(tt.want), "%v", errs)
		})
	}
}

// createAll calls ValidateCreate on every webhook with a machine config and the same tasks on
// the cluster, keyed by webhook.
func createAll(config infrastructurev1.TinkerbellMachineConfig) map[string]func() (admission.Warnings, error) {
	cluster := infrastructurev1.TinkerbellClusterSpec{Tasks: config.Tasks}

	return map[string]func() (admission.Warnings, error){
		"TinkerbellMachine": func() (admission.Warnings, error) {
			return (&TinkerbellMachine{}).ValidateCreate(context.Background(), &infrastructurev1.TinkerbellMachine{
				Spec: infrastructurev1.TinkerbellMachineSpec{TinkerbellMachineConfig: config},
			})
		},
		"TinkerbellMachineTemplate": func() (admission.Warnings, error) {
			tmt := &infrastructurev1.TinkerbellMachineTemplate{}
			tmt.Spec.Template.Spec = config

			return (&TinkerbellMachineTemplate{}).ValidateCreate(context.Background(), tmt)
		},
		"TinkerbellCluster": func() (admission.Warnings, error) {
			return (&TinkerbellCluster{}).ValidateCreate(context.Background(), &infrastructurev1.TinkerbellCluster{Spec: cluster})
		},
		"TinkerbellClusterTemplate": func() (admission.Warnings, error) {
			tct := &infrastructurev1.TinkerbellClusterTemplate{}
			tct.Spec.Template.Spec = cluster

			return (&TinkerbellClusterTemplate{}).ValidateCreate(context.Background(), tct)
		},
	}
}

func Test_webhooks_accept_tasks_without_warning(t *testing.T) {
	t.Parallel()

	config := infrastructurev1.TinkerbellMachineConfig{Tasks: []infrastructurev1.MachineTask{inline(), ref("b")}}

	for kind, create := range createAll(config) {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			warnings, err := create()
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(warnings).To(BeEmpty())
		})
	}
}

func Test_webhooks_reject_an_entry_with_two_tasks(t *testing.T) {
	t.Parallel()

	both := inline()
	both.TaskRef = &infrastructurev1.TaskRef{Name: "shared"}

	for kind, create := range createAll(infrastructurev1.TinkerbellMachineConfig{Tasks: []infrastructurev1.MachineTask{both}}) {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			_, err := create()
			g.Expect(err).To(MatchError(ContainSubstring("exactly one of taskRef and taskInline must be set")))
		})
	}
}

// v1alpha1Template is a Tinkerbell v1alpha1 Template with one task, run on worker.
func v1alpha1Template(worker string) string {
	return `version: "0.1"
name: install
global_timeout: 600
tasks:
  - name: "os installation"
    worker: "` + worker + `"
    actions:
      - name: "write image"
        image: quay.io/tinkerbell/actions/image2disk:latest
        timeout: 60
`
}

// A v1beta1 client names a Tinkerbell v1alpha1 Template; its write converts to a v1beta2 object
// with the tasks the Template converts to, which the webhook accepts like tasks written through
// v1beta2.
func Test_webhook_accepts_a_v1beta1_write_whose_template_converts(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// Tasks written through v1beta2 before are replaced: the template is what v1beta1 says.
	hub := &infrastructurev1.TinkerbellMachine{}
	hub.Spec.Tasks = []infrastructurev1.MachineTask{inline()}

	spoke := &infrav1beta1.TinkerbellMachine{}
	g.Expect(infrav1beta1.ConvertMachineFromHub(spoke, hub)).To(Succeed())

	spoke.Spec.TemplateOverride = v1alpha1Template("{{.device_1}}")

	written := &infrastructurev1.TinkerbellMachine{}
	g.Expect(infrav1beta1.ConvertMachineToHub(spoke, written, nil)).To(Succeed())
	g.Expect(written.Spec.Tasks).To(HaveLen(1))
	g.Expect(written.Spec.Tasks[0].Name).To(Equal("os-installation"))
	g.Expect(written.Spec.Tasks[0].TaskInline).NotTo(BeNil())

	warnings, err := (&TinkerbellMachine{}).ValidateCreate(context.Background(), written)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(warnings).To(BeEmpty())
}

// A Template with no Tinkerbell v1alpha2 form converts to an object without tasks that says why.
// The webhook refuses the write that makes an object so, and lets the later writes of an object
// that already is through: among them the one that removes its finalizer.
func Test_webhooks_reject_a_v1beta1_write_whose_template_does_not_convert(t *testing.T) {
	t.Parallel()

	const reason = "runs on worker"

	// A task that runs on another machine than the one being provisioned.
	data := v1alpha1Template("{{.device_2}}")

	t.Run("TinkerbellMachine", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		spoke := &infrav1beta1.TinkerbellMachine{}
		spoke.Spec.TemplateOverride = data

		written := &infrastructurev1.TinkerbellMachine{}
		g.Expect(infrav1beta1.ConvertMachineToHub(spoke, written, nil)).To(Succeed())
		g.Expect(written.Spec.Tasks).To(BeEmpty())
		g.Expect(written.Annotations).To(HaveKey(infrastructurev1.AnnotationNotTranslated))

		w := &TinkerbellMachine{}

		_, err := w.ValidateCreate(context.Background(), written)
		g.Expect(err).To(MatchError(And(ContainSubstring("spec.templateOverride"), ContainSubstring(reason))))

		_, err = w.ValidateUpdate(context.Background(), &infrastructurev1.TinkerbellMachine{}, written)
		g.Expect(err).To(MatchError(ContainSubstring(reason)), "an update that sets such a template")

		warnings, err := w.ValidateUpdate(context.Background(), written.DeepCopy(), written)
		g.Expect(err).NotTo(HaveOccurred(), "an object that already is so stays writable")
		g.Expect(warnings).To(ConsistOf(ContainSubstring(reason)))
	})

	t.Run("TinkerbellMachineTemplate", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		spoke := &infrav1beta1.TinkerbellMachineTemplate{}
		spoke.Spec.Template.Spec.TemplateOverride = data

		written := &infrastructurev1.TinkerbellMachineTemplate{}
		g.Expect(infrav1beta1.ConvertMachineTemplateToHub(spoke, written, nil)).To(Succeed())

		_, err := (&TinkerbellMachineTemplate{}).ValidateCreate(context.Background(), written)
		g.Expect(err).To(MatchError(And(ContainSubstring("spec.template.spec.templateOverride"), ContainSubstring(reason))))
	})

	t.Run("TinkerbellCluster", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		spoke := &infrav1beta1.TinkerbellCluster{}
		spoke.Spec.TemplateOverride = data

		written := &infrastructurev1.TinkerbellCluster{}
		g.Expect(infrav1beta1.ConvertClusterToHub(spoke, written, nil)).To(Succeed())

		w := &TinkerbellCluster{}

		_, err := w.ValidateCreate(context.Background(), written)
		g.Expect(err).To(MatchError(And(ContainSubstring("spec.templateOverride"), ContainSubstring(reason))))

		_, err = w.ValidateUpdate(context.Background(), written.DeepCopy(), written)
		g.Expect(err).NotTo(HaveOccurred())
	})
}

// A v1beta1 cluster names a Template object. The conversion reads no object: the v1beta2 cluster
// carries the reference in an annotation, and the webhook accepts it with a warning.
func Test_webhook_warns_about_a_v1beta1_template_reference(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	spoke := &infrav1beta1.TinkerbellCluster{}
	spoke.Spec.TemplateOverrideRef = &infrav1beta1.ObjectRef{Name: "install", Namespace: "tink"}

	written := &infrastructurev1.TinkerbellCluster{}
	g.Expect(infrav1beta1.ConvertClusterToHub(spoke, written, nil)).To(Succeed())
	g.Expect(written.Annotations).To(HaveKeyWithValue(infrastructurev1.AnnotationTemplateRef, "tink/install"))

	warnings, err := (&TinkerbellCluster{}).ValidateCreate(context.Background(), written)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(warnings).To(ConsistOf(And(ContainSubstring("templateOverrideRef is deprecated"), ContainSubstring(`"tink/install"`))))
}

func TestValidateDeprovisionRejectsInlineReferences(t *testing.T) {
	t.Parallel()

	tasks := []infrastructurev1.MachineTask{{
		Name: "wipe",
		TaskInline: &infrastructurev1.TaskSpec{
			Actions:    []infrastructurev1.TaskAction{{Name: "wipe", Image: "alpine"}},
			References: map[string]infrastructurev1.TaskReference{"secret": {Resource: "secrets", Name: "s"}},
		},
	}}

	errs := validateDeprovision(field.NewPath("spec", "deprovision"), &infrastructurev1.Deprovision{Tasks: tasks})
	if len(errs) == 0 {
		t.Fatal("an inline deprovision Task with references must be rejected")
	}

	if errs := validateDeprovision(field.NewPath("spec", "deprovision"), nil); len(errs) != 0 {
		t.Errorf("no deprovision is valid: %v", errs)
	}
}
