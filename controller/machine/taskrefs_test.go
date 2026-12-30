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

package machine //nolint:testpackage

import (
	"strings"
	"testing"
	"text/template"

	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	"github.com/tinkerbell/tinkerbell/api/conversion"
	tinkv1 "github.com/tinkerbell/tinkerbell/api/v1alpha1/tinkerbell"
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// twoTaskTemplate is a v1alpha1 Template of two tasks, each running on worker.
const twoTaskTemplate = `version: "0.1"
name: two
global_timeout: 600
tasks:
  - name: "first"
    worker: "@WORKER@"
    actions:
      - name: "a"
        image: alpine
        timeout: 60
  - name: "second"
    worker: "@WORKER@"
    actions:
      - name: "b"
        image: alpine
        timeout: 60
`

// templateTasks returns the Tasks Tinkerbell translates the v1alpha1 Template named name, with
// data twoTaskTemplate (its @WORKER@ being worker), to, in namespace.
func templateTasks(t *testing.T, name, namespace, worker string) []tinkv2.Task {
	t.Helper()

	conv, err := conversion.ConvertTemplate(strings.ReplaceAll(twoTaskTemplate, "@WORKER@", worker), template.FuncMap{})
	if err != nil {
		t.Fatalf("converting the template: %v", err)
	}

	return conversion.TemplateTasks(&tinkv1.Template{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}, conv)
}

// taskObjects returns tasks as objects for a fake client.
func taskObjects(tasks []tinkv2.Task) []client.Object {
	objects := make([]client.Object, len(tasks))
	for i := range tasks {
		objects[i] = tasks[i].DeepCopy()
	}

	return objects
}

func Test_templateRefTasks(t *testing.T) {
	t.Parallel()

	const device = `{{.device_1}}`

	t.Run("the Tasks of the Template are found, in the order of the Template", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		translated := templateTasks(t, "legacy", wfNamespace, device)
		g.Expect(translated).To(HaveLen(2))

		// Listed out of order, with a Task of another Template among them.
		other := templateTasks(t, "other", wfNamespace, device)
		objects := taskObjects([]tinkv2.Task{translated[1], other[0], translated[0], other[1]})

		scope := workflowTestScope(g, objects...)

		got, err := scope.templateRefTasks("legacy")
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(got).To(Equal([]infrastructurev1.MachineTask{
			{Name: "first", TaskRef: &infrastructurev1.TaskRef{Name: translated[0].Name, Namespace: wfNamespace}},
			{Name: "second", TaskRef: &infrastructurev1.TaskRef{Name: translated[1].Name, Namespace: wfNamespace}},
		}))
		g.Expect(recordedEvents(scope)).To(BeEmpty())
	})

	t.Run("a namespace in the reference", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		translated := templateTasks(t, "legacy", "elsewhere", device)
		scope := workflowTestScope(g, taskObjects(translated)...)

		// The default namespace, the Tinkerbell one, has none of them.
		_, err := scope.templateRefTasks("legacy")
		g.Expect(err).To(MatchError(ErrTemplateNotTranslated))

		got, err := scope.templateRefTasks("elsewhere/legacy")
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(got).To(HaveLen(2))
		g.Expect(got[0].TaskRef.Namespace).To(Equal("elsewhere"))
		g.Expect(got[1].TaskRef.Namespace).To(Equal("elsewhere"))
	})

	t.Run("no Task follows the Template", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		other := templateTasks(t, "other", wfNamespace, device)
		scope := workflowTestScope(g, taskObjects(other)...)

		got, err := scope.templateRefTasks("legacy")
		g.Expect(err).To(MatchError(ErrTemplateNotTranslated))
		g.Expect(got).To(BeNil())
		g.Expect(err.Error()).To(ContainSubstring("tink/legacy"))
		g.Expect(recordedEvents(scope)).To(ContainElement(HavePrefix("Warning " + templateNotTranslatedReason)))
	})

	t.Run("one Task of the set is missing", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		translated := templateTasks(t, "legacy", wfNamespace, device)
		scope := workflowTestScope(g, taskObjects(translated[:1])...)

		_, err := scope.templateRefTasks("legacy")
		g.Expect(err).To(MatchError(ErrTemplateNotTranslated))
		g.Expect(recordedEvents(scope)).To(ContainElement(HavePrefix("Warning " + templateNotTranslatedReason)))
	})

	t.Run("a task that runs on another worker", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		translated := templateTasks(t, "legacy", wfNamespace, `{{.device_2}}`)
		scope := workflowTestScope(g, taskObjects(translated)...)

		_, err := scope.templateRefTasks("legacy")
		g.Expect(err).To(MatchError(ErrTemplateNotTranslated))
		g.Expect(err.Error()).To(ContainSubstring("does not run on the machine"))
	})

	t.Run("a task with a literal worker", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		translated := templateTasks(t, "legacy", wfNamespace, "aa:bb:cc:dd:ee:ff")
		scope := workflowTestScope(g, taskObjects(translated)...)

		_, err := scope.templateRefTasks("legacy")
		g.Expect(err).To(MatchError(ErrTemplateNotTranslated))
	})
}

func Test_taskSource_cluster_template_ref_not_translated(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	scope := workflowTestScope(g)
	scope.tinkerbellCluster.Annotations = map[string]string{infrastructurev1.AnnotationTemplateRef: "legacy"}

	tasks, origin, err := scope.taskSource(workflowTestHardware(false))
	g.Expect(err).To(MatchError(ErrTemplateNotTranslated))
	g.Expect(tasks).To(BeNil())
	g.Expect(origin).To(Equal(sourceClusterTemplate))
}

func Test_createWorkflow_runs_the_tasks_of_a_cluster_template(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	translated := templateTasks(t, "legacy", wfNamespace, `{{.device_1}}`)
	hw := workflowTestHardware(false)
	scope := workflowTestScope(g, append(taskObjects(translated), hw)...)
	scope.tinkerbellCluster.Annotations = map[string]string{infrastructurev1.AnnotationTemplateRef: "legacy"}

	g.Expect(scope.createWorkflow(hw)).To(Succeed())

	wf := getWorkflow(g, scope)
	g.Expect(taskRefs(wf)).To(Equal([]tinkv2.SimpleReference{{Name: translated[0].Name}, {Name: translated[1].Name}}))

	// The Template's Tasks are the user's: CAPT neither labels nor owns them.
	g.Expect(listTasks(g, scope)).To(HaveLen(2))

	for _, task := range listTasks(g, scope) {
		g.Expect(task.Labels).NotTo(HaveKey(LabelMachineName))
	}
}

func Test_noTasksError(t *testing.T) {
	t.Parallel()

	t.Run("plain", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		err := workflowTestScope(g).noTasksError()
		g.Expect(err).To(MatchError(ErrNoTasksFound))
		g.Expect(err.Error()).To(Equal(ErrNoTasksFound.Error()))
	})

	t.Run("the machine's template was not translated", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		scope := workflowTestScope(g)
		scope.tinkerbellMachine.Annotations = map[string]string{infrastructurev1.AnnotationNotTranslated: "uses range"}

		err := scope.noTasksError()
		g.Expect(err).To(MatchError(ErrNoTasksFound))
		g.Expect(err.Error()).To(SatisfyAll(ContainSubstring("TinkerbellMachine"), ContainSubstring("uses range")))
	})

	t.Run("the cluster's template was not translated", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		scope := workflowTestScope(g)
		scope.tinkerbellCluster.Annotations = map[string]string{infrastructurev1.AnnotationNotTranslated: "uses if"}

		err := scope.noTasksError()
		g.Expect(err).To(MatchError(ErrNoTasksFound))
		g.Expect(err.Error()).To(SatisfyAll(ContainSubstring("TinkerbellCluster"), ContainSubstring("uses if")))
	})

	t.Run("the machine's reason comes first", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		scope := workflowTestScope(g)
		scope.tinkerbellMachine.Annotations = map[string]string{infrastructurev1.AnnotationNotTranslated: "machine reason"}
		scope.tinkerbellCluster.Annotations = map[string]string{infrastructurev1.AnnotationNotTranslated: "cluster reason"}

		g.Expect(scope.noTasksError().Error()).To(ContainSubstring("machine reason"))
	})
}

func Test_machineBootOptions(t *testing.T) {
	t.Parallel()

	customboot := &infrastructurev1.TaskCustomboot{
		PreOperations: []infrastructurev1.BMCOperations{{PowerAction: ptr.To(infrastructurev1.PowerActionHardOff)}},
	}

	tests := map[string]struct {
		withBMC bool
		options infrastructurev1.BootOptions
		want    *infrastructurev1.TaskBootOptions
		wantErr error
	}{
		"no BMC, no options": {
			want: &infrastructurev1.TaskBootOptions{ToggleNetboot: true},
		},
		"no BMC ignores the boot mode": {
			options: infrastructurev1.BootOptions{BootMode: infrastructurev1.BootModeIsoboot},
			want:    &infrastructurev1.TaskBootOptions{ToggleNetboot: true},
		},
		"BMC without a boot mode": {
			withBMC: true,
			want:    &infrastructurev1.TaskBootOptions{ToggleNetboot: true},
		},
		"netboot": {
			withBMC: true,
			options: infrastructurev1.BootOptions{BootMode: infrastructurev1.BootModeNetboot},
			want:    &infrastructurev1.TaskBootOptions{ToggleNetboot: true, BootMode: infrastructurev1.BootModeNetboot},
		},
		"isoboot gets the MAC before the file name": {
			withBMC: true,
			options: infrastructurev1.BootOptions{BootMode: infrastructurev1.BootModeIsoboot, ISOURL: "http://smee:7171/iso/hook.iso"},
			want: &infrastructurev1.TaskBootOptions{
				ToggleNetboot: true, BootMode: infrastructurev1.BootModeIsoboot,
				ISOURL: "http://smee:7171/iso/52-54-00-00-00-01/hook.iso",
			},
		},
		"isoboot without a URL": {
			withBMC: true,
			options: infrastructurev1.BootOptions{BootMode: infrastructurev1.BootModeIsoboot},
			wantErr: errISOBootURLRequired,
		},
		"customboot is passed through": {
			withBMC: true,
			options: infrastructurev1.BootOptions{BootMode: infrastructurev1.BootModeCustomboot, Customboot: customboot},
			want:    &infrastructurev1.TaskBootOptions{ToggleNetboot: true, BootMode: infrastructurev1.BootModeCustomboot, Customboot: customboot},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			hw := workflowTestHardware(tc.withBMC)
			scope := workflowTestScope(g, hw)
			scope.tinkerbellMachine.Spec.BootOptions = tc.options

			got, err := scope.machineBootOptions(hw)
			if tc.wantErr != nil {
				g.Expect(err).To(MatchError(tc.wantErr))

				return
			}

			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(got).To(Equal(tc.want))
		})
	}
}

// The isoboot URL is not a URL: the error says which option.
func Test_machineBootOptions_unparseable_iso_url(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(true)
	scope := workflowTestScope(g, hw)
	scope.tinkerbellMachine.Spec.BootOptions = infrastructurev1.BootOptions{BootMode: infrastructurev1.BootModeIsoboot, ISOURL: "http://[::1"}

	_, err := scope.machineBootOptions(hw)
	g.Expect(err).To(HaveOccurred())
	g.Expect(err.Error()).To(ContainSubstring("isoURL"))
}
