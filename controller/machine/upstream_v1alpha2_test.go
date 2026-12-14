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

package machine

// Tests of what the move to upstream's v1alpha2 types changed in how CAPT provisions a machine.

import (
	"strings"
	"testing"

	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// A Workflow task that targets a Hardware runs on the Hardware's Agent, so CAPT makes that Agent
// the one it has always run the machine's tasks on: spec.instance.lookupID.
func Test_ensureHardwareAgent(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		agent     *tinkv2.Agent
		lookupID  string
		want      *tinkv2.Agent
		wantEvent string
	}{
		"no_agent_gets_the_lookup_id": {
			lookupID: wfAgent,
			want:     &tinkv2.Agent{ID: wfAgent},
		},
		"another_agent_is_replaced": {
			agent:     &tinkv2.Agent{ID: "other", Authentication: &tinkv2.Authentication{TPM: &tinkv2.TPM{EKPublicKeyHash: "h"}}},
			lookupID:  wfAgent,
			want:      &tinkv2.Agent{ID: wfAgent, Authentication: &tinkv2.Authentication{TPM: &tinkv2.TPM{EKPublicKeyHash: "h"}}},
			wantEvent: "Warning HardwareAgentChanged",
		},
		"the_same_agent_is_kept": {
			agent:    &tinkv2.Agent{ID: wfAgent},
			lookupID: wfAgent,
			want:     &tinkv2.Agent{ID: wfAgent},
		},
		"without_a_lookup_id_the_agent_is_kept": {
			agent: &tinkv2.Agent{ID: "agent-1"},
			want:  &tinkv2.Agent{ID: "agent-1"},
		},
		"neither_sets_nothing": {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			hw := workflowTestHardware(false)
			hw.Spec.Agent = tc.agent
			hw.Spec.Instance.LookupID = tc.lookupID
			scope := workflowTestScope(g, "", hw)

			g.Expect(scope.ensureHardwareAgent(hw)).To(Succeed())

			stored := &tinkv2.Hardware{}
			g.Expect(scope.tinkerbellClient.Get(scope.ctx, client.ObjectKeyFromObject(hw), stored)).To(Succeed())
			g.Expect(stored.Spec.Agent).To(Equal(tc.want))

			if tc.wantEvent == "" {
				g.Expect(recordedEvents(scope)).To(BeEmpty())
			} else {
				g.Expect(recordedEvents(scope)).To(ContainElement(SatisfyAll(HavePrefix(tc.wantEvent), ContainSubstring(`"other"`))))
			}
		})
	}
}

// A Workflow runs Tasks of its own namespace only.
func Test_createTaskWorkflow_refuses_a_task_in_another_namespace(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	scope := workflowTestScope(g, "", hw, sharedTask("shared", "elsewhere"))
	scope.tinkerbellMachine.Spec.Tasks = []infrastructurev1.MachineTask{
		inlineTask("a"),
		{Name: "shared", TaskRef: &infrastructurev1.TaskRef{Name: "shared", Namespace: "elsewhere"}},
	}

	err := scope.createWorkflow(hw)
	g.Expect(err).To(MatchError(ErrTaskOutsideNamespace))
	g.Expect(err.Error()).To(ContainSubstring("elsewhere/shared"))
	expectNothingCreated(g, scope)
	g.Expect(recordedEvents(scope)).To(ContainElement(HavePrefix("Warning TaskOutsideNamespace")))
}

// The machine variables and device_1 share the Workflow's vars with spec.vars; they win.
func Test_taskWorkflow_machine_variables_win_over_vars(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	scope := workflowTestScope(g, "", hw)
	scope.tinkerbellMachine.Spec.Tasks = []infrastructurev1.MachineTask{inlineTask("install")}
	scope.tinkerbellMachine.Spec.Vars = map[string]string{"device_1": "mine", "hardware_name": wfHardware, "disk": "/dev/sda"}

	g.Expect(scope.createWorkflow(hw)).To(Succeed())

	vars := getWorkflow(g, scope).Spec.Vars
	g.Expect(vars).To(HaveKeyWithValue("device_1", wfAgent))
	g.Expect(vars).To(HaveKeyWithValue("hardware_name", wfHardware))
	g.Expect(vars).To(HaveKeyWithValue("disk", "/dev/sda"))

	// Only a value that is replaced is reported.
	g.Expect(recordedEvents(scope)).To(ContainElement(SatisfyAll(
		HavePrefix("Warning VarsOverridden"), ContainSubstring("device_1"), Not(ContainSubstring("hardware_name")))))
	g.Expect(scope.tinkerbellMachine.Spec.Vars).To(HaveKeyWithValue("device_1", "mine"), "the machine's spec is not changed")
}

// Inline Tasks were written against Tinkerbell's earlier v1alpha2 paths; CAPT rewrites them when
// it creates the Task, and says which it could not.
func Test_createWorkflow_rewrites_inline_task_paths(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	scope := workflowTestScope(g, "", hw)
	scope.tinkerbellMachine.Spec.Tasks = []infrastructurev1.MachineTask{{
		Name: "install",
		TaskInline: &infrastructurev1.TaskSpec{Actions: []infrastructurev1.TaskAction{{
			Name:  "write",
			Image: "quay.io/x/image2disk",
			Env: map[string]string{
				"WORKER": "{{ .workflow.spec.globals.templateMap.device_1 }}",
				"ARCH":   "{{ .hardware.spec.arch }}",
				"TLS":    "{{ .hardware.spec.bmc.connection.insecureTLS }}",
			},
		}}},
	}}

	g.Expect(scope.createWorkflow(hw)).To(Succeed())

	tasks := listTasks(g, scope)
	g.Expect(tasks).To(HaveLen(1))
	g.Expect(tasks[0].Spec.Actions[0].Env).To(Equal(map[string]string{
		"WORKER": "{{ .workflow.spec.vars.device_1 }}",
		"ARCH":   "{{ .hardware.spec.platform.arch }}",
		"TLS":    "{{ .hardware.spec.bmc.connection.insecureTLS }}",
	}))
	g.Expect(recordedEvents(scope)).To(ContainElement(SatisfyAll(
		HavePrefix("Warning TaskTemplatePathsNotRewritten"), ContainSubstring("spec.actions[0].env.TLS"))))
}

// A template task whose worker is not the Hardware's Agent cannot run natively: a v1alpha2 task
// targeting the Hardware runs on the Hardware's Agent. It runs in v1alpha1 compatibility mode.
func Test_createWorkflow_template_worker_on_another_agent_runs_in_compatibility_mode(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	data := strings.Replace(talosTemplate, `worker: "{{.device_1}}"`, `worker: "aa:bb:cc:dd:ee:ff"`, 1)
	hw := workflowTestHardware(false)
	scope := workflowTestScope(g, data, hw)

	g.Expect(scope.createWorkflow(hw)).To(Succeed())

	wf := getWorkflow(g, scope)
	g.Expect(wf.Annotations).To(HaveKeyWithValue(AnnotationCompatibilityMode, ContainSubstring("aa:bb:cc:dd:ee:ff")))
	g.Expect(listTasks(g, scope)).To(BeEmpty())
}

// Tinkerbell leaves a Workflow it cannot render unstarted; once it has started, a False
// TemplateRenderedSuccess no longer stops the machine.
func Test_notRenderedMessage(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	wf := &tinkv2.Workflow{}
	wf.Status.Conditions = []metav1.Condition{{Type: tinkv2.TemplateRenderedSuccess, Status: metav1.ConditionFalse, Reason: tinkv2.ReasonRenderFailed, Message: "boom"}}
	g.Expect(notRenderedMessage(wf)).To(Equal("boom"))

	wf.Status.StartTime = &metav1.Time{}
	g.Expect(notRenderedMessage(wf)).To(BeEmpty())
}
