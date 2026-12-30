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
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	"github.com/tinkerbell/tinkerbell/api/conversion"
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// inlineTask is a tasks entry with a one-action inline Task.
func inlineTask(name string) infrastructurev1.MachineTask {
	return infrastructurev1.MachineTask{
		Name:       name,
		TaskInline: &infrastructurev1.TaskSpec{Actions: []infrastructurev1.TaskAction{{Name: name + "-action", Image: "alpine"}}},
	}
}

// refTask is a tasks entry referencing the Task named task.
func refTask(name, task string) infrastructurev1.MachineTask {
	return infrastructurev1.MachineTask{Name: name, TaskRef: &infrastructurev1.TaskRef{Name: task}}
}

func Test_hardwareTaskRefs(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name       string
		annotation *string
		want       []string
	}{
		{name: "absent"},
		{name: "empty", annotation: new("")},
		{name: "one", annotation: new("a"), want: []string{"a"}},
		{name: "untidy", annotation: new(" a, ,b,"), want: []string{"a", "b"}},
		{name: "duplicates are kept", annotation: new("a,a"), want: []string{"a", "a"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			hw := workflowTestHardware(false)
			if tt.annotation != nil {
				hw.Annotations = map[string]string{HardwareTaskRefsAnnotation: *tt.annotation}
			}

			got := hardwareTaskRefs(hw)
			if len(tt.want) == 0 {
				g.Expect(got).To(BeEmpty())

				return
			}

			names := make([]string, 0, len(got))

			for _, task := range got {
				g.Expect(task.TaskRef).NotTo(BeNil())
				g.Expect(task.TaskInline).To(BeNil())
				g.Expect(task.TaskRef.Namespace).To(Equal(hw.Namespace))
				g.Expect(task.Name).To(Equal(task.TaskRef.Name))

				names = append(names, task.TaskRef.Name)
			}

			g.Expect(names).To(Equal(tt.want))
		})
	}
}

func Test_taskSource(t *testing.T) {
	t.Parallel()

	tasks := []infrastructurev1.MachineTask{inlineTask("a")}

	// translated are the Tasks Tinkerbell translated the Template "legacy" to.
	translated := templateTasks(t, "legacy", wfNamespace, `{{.device_1}}`)

	for _, tt := range []struct {
		name        string
		machine     infrastructurev1.TinkerbellMachineConfig
		annotations map[string]string
		cluster     infrastructurev1.TinkerbellClusterSpec
		clusterRef  string
		wantLen     int
		wantOrigin  string
	}{
		{
			name:       "machine tasks beat cluster tasks",
			machine:    infrastructurev1.TinkerbellMachineConfig{Tasks: tasks},
			cluster:    infrastructurev1.TinkerbellClusterSpec{Tasks: []infrastructurev1.MachineTask{inlineTask("x"), inlineTask("y")}},
			wantLen:    1,
			wantOrigin: sourceMachine,
		},
		{
			name:        "machine tasks beat the hardware annotation",
			machine:     infrastructurev1.TinkerbellMachineConfig{Tasks: tasks},
			annotations: map[string]string{HardwareTaskRefsAnnotation: "shared,other"},
			wantLen:     1,
			wantOrigin:  sourceMachine,
		},
		{
			name:       "machine tasks beat the cluster template ref",
			machine:    infrastructurev1.TinkerbellMachineConfig{Tasks: tasks},
			clusterRef: "legacy",
			wantLen:    1,
			wantOrigin: sourceMachine,
		},
		{
			name:        "hardware task annotation beats cluster tasks",
			annotations: map[string]string{HardwareTaskRefsAnnotation: "shared"},
			cluster:     infrastructurev1.TinkerbellClusterSpec{Tasks: []infrastructurev1.MachineTask{inlineTask("x"), inlineTask("y")}},
			wantLen:     1,
			wantOrigin:  sourceHardware,
		},
		{
			name:        "hardware task annotation beats the cluster template ref",
			annotations: map[string]string{HardwareTaskRefsAnnotation: "shared,other"},
			clusterRef:  "legacy",
			wantLen:     2,
			wantOrigin:  sourceHardware,
		},
		{
			name:       "cluster tasks alone",
			cluster:    infrastructurev1.TinkerbellClusterSpec{Tasks: tasks},
			wantLen:    1,
			wantOrigin: sourceCluster,
		},
		{
			name:       "cluster tasks beat the cluster template ref",
			cluster:    infrastructurev1.TinkerbellClusterSpec{Tasks: tasks},
			clusterRef: "legacy",
			wantLen:    1,
			wantOrigin: sourceCluster,
		},
		{
			name:       "cluster template ref alone",
			clusterRef: "legacy",
			wantLen:    2,
			wantOrigin: sourceClusterTemplate,
		},
		{
			name: "nothing",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			objects := make([]client.Object, 0, len(translated))
			for i := range translated {
				objects = append(objects, &translated[i])
			}

			scope := workflowTestScope(g, objects...)
			scope.tinkerbellMachine.Spec.TinkerbellMachineConfig = tt.machine
			scope.tinkerbellCluster.Spec = tt.cluster

			if tt.clusterRef != "" {
				scope.tinkerbellCluster.Annotations = map[string]string{infrastructurev1.AnnotationTemplateRef: tt.clusterRef}
			}

			hw := workflowTestHardware(false)
			hw.Annotations = tt.annotations

			got, origin, err := scope.taskSource(hw)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(got).To(HaveLen(tt.wantLen))
			g.Expect(origin).To(Equal(tt.wantOrigin))
		})
	}
}

func Test_taskBootOptions_explicit_are_converted_as_written(t *testing.T) {
	t.Parallel()

	off := infrastructurev1.PowerActionHardOff
	first := &infrastructurev1.TaskBootOptions{ToggleNetboot: true, BootMode: infrastructurev1.BootModeNetboot}
	last := &infrastructurev1.TaskBootOptions{
		BootMode: infrastructurev1.BootModeCustomboot,
		Customboot: &infrastructurev1.TaskCustomboot{
			PostOperations: []infrastructurev1.BMCOperations{{PowerAction: &off}},
		},
	}
	wantFirst := &tinkv2.Boot{Method: tinkv2.BootMethodNetboot, NetbootPolicy: tinkv2.NetbootPolicyEnabledDuringTask}
	wantLast := &tinkv2.Boot{
		Method:     tinkv2.BootMethodCustomBoot,
		CustomBoot: &tinkv2.CustomBoot{PostOperations: []rufiov2.Operation{{Power: ptr.To(rufiov2.PowerOperationOff)}}},
	}

	tasks := []infrastructurev1.MachineTask{inlineTask("a"), refTask("b", "shared"), inlineTask("c")}
	tasks[0].BootOptions = first
	tasks[2].BootOptions = last

	for _, withBMC := range []bool{true, false} {
		g := NewWithT(t)

		hw := workflowTestHardware(withBMC)
		scope := workflowTestScope(g)
		// The machine's own boot options give way to the entries'.
		scope.tinkerbellMachine.Spec.BootOptions = infrastructurev1.BootOptions{BootMode: infrastructurev1.BootModeNetboot}

		got, err := scope.taskBootOptions(hw, tasks)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(got).To(HaveLen(3))
		g.Expect(cmp.Diff(wantFirst, got[0])).To(BeEmpty(), "with BMC: %v", withBMC)
		g.Expect(got[1]).To(BeNil(), "with BMC: %v", withBMC)
		g.Expect(cmp.Diff(wantLast, got[2])).To(BeEmpty(), "with BMC: %v", withBMC)
	}
}

func Test_taskBootOptions_default_goes_on_the_first_entry(t *testing.T) {
	t.Parallel()

	tasks := []infrastructurev1.MachineTask{inlineTask("a"), refTask("b", "shared")}

	for withBMC, want := range map[bool]*tinkv2.Boot{
		true:  {Method: tinkv2.BootMethodNetboot, NetbootPolicy: tinkv2.NetbootPolicyEnabledDuringTask},
		false: {NetbootPolicy: tinkv2.NetbootPolicyEnabledDuringTask},
	} {
		g := NewWithT(t)

		hw := workflowTestHardware(withBMC)
		scope := workflowTestScope(g)
		scope.tinkerbellMachine.Spec.BootOptions = infrastructurev1.BootOptions{BootMode: infrastructurev1.BootModeNetboot}

		got, err := scope.taskBootOptions(hw, tasks)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(got).To(HaveLen(2))
		g.Expect(got[0]).To(Equal(want), "with BMC: %v", withBMC)
		g.Expect(got[1]).To(BeNil(), "with BMC: %v", withBMC)
	}
}

func Test_taskBootOptions_default_iso(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(true)
	scope := workflowTestScope(g)
	scope.tinkerbellMachine.Spec.BootOptions = infrastructurev1.BootOptions{
		BootMode: infrastructurev1.BootModeIsoboot,
		ISOURL:   "http://smee:7171/iso/hook.iso",
	}

	got, err := scope.taskBootOptions(hw, []infrastructurev1.MachineTask{inlineTask("a")})
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(got).To(Equal([]*tinkv2.Boot{{
		Method:        tinkv2.BootMethodISOBoot,
		NetbootPolicy: tinkv2.NetbootPolicyEnabledDuringTask,
		ISOBoot:       &tinkv2.ISOBoot{URL: "http://smee:7171/iso/52-54-00-00-00-01/hook.iso"},
	}}))
}

func Test_taskBootOptions_default_iso_needs_a_url(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(true)
	scope := workflowTestScope(g)
	scope.tinkerbellMachine.Spec.BootOptions = infrastructurev1.BootOptions{BootMode: infrastructurev1.BootModeIsoboot}

	_, err := scope.taskBootOptions(hw, []infrastructurev1.MachineTask{inlineTask("a")})
	g.Expect(err).To(MatchError(errISOBootURLRequired))
}

func Test_taskBootOptions_default_customboot(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(true)
	scope := workflowTestScope(g)
	scope.tinkerbellMachine.Spec.BootOptions = infrastructurev1.BootOptions{
		BootMode: infrastructurev1.BootModeCustomboot,
		Customboot: &infrastructurev1.TaskCustomboot{
			PreOperations: []infrastructurev1.BMCOperations{{VirtualMediaAction: &infrastructurev1.BMCVirtualMediaAction{
				Kind: infrastructurev1.VirtualMediaCD, MediaURL: "http://smee/hook.iso",
			}}},
		},
	}

	got, err := scope.taskBootOptions(hw, []infrastructurev1.MachineTask{inlineTask("a")})
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(got).To(Equal([]*tinkv2.Boot{{
		Method:        tinkv2.BootMethodCustomBoot,
		NetbootPolicy: tinkv2.NetbootPolicyEnabledDuringTask,
		CustomBoot: &tinkv2.CustomBoot{PreOperations: []rufiov2.Operation{{VirtualMedia: &rufiov2.VirtualMediaOperation{
			Kind: rufiov2.VirtualMediaCD, State: rufiov2.VirtualMediaStateInserted, URL: "http://smee/hook.iso",
		}}}},
	}}))
}

// sharedTask is a Task the user manages, which CAPT only references.
func sharedTask(name, namespace string) *tinkv2.Task {
	return &tinkv2.Task{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec:       tinkv2.TaskSpec{Actions: []tinkv2.Action{{Name: "shared", Image: "alpine"}}},
	}
}

// taskRefs returns the Task references of wf's tasks, in order.
func taskRefs(wf *tinkv2.Workflow) []tinkv2.SimpleReference {
	refs := make([]tinkv2.SimpleReference, 0, len(wf.Spec.Tasks))
	for _, task := range wf.Spec.Tasks {
		refs = append(refs, *task.TaskRef)
	}

	return refs
}

func Test_createWorkflow_runs_inline_tasks(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	scope := workflowTestScope(g, hw)
	scope.tinkerbellMachine.Spec.Tasks = []infrastructurev1.MachineTask{inlineTask("install")}

	g.Expect(scope.createWorkflow(hw)).To(Succeed())

	task := &tinkv2.Task{}
	g.Expect(scope.tinkerbellClient.Get(scope.ctx, types.NamespacedName{Name: "machine-1-install", Namespace: wfNamespace}, task)).To(Succeed())
	expectOwnedByMachine(g, scope, task)
	g.Expect(task.Spec).To(Equal(tinkv2.TaskSpec{Actions: []tinkv2.Action{{Name: "install-action", Image: "alpine"}}}))

	wf := getWorkflow(g, scope)
	expectOwnedByMachine(g, scope, wf)
	g.Expect(wf.Annotations).NotTo(HaveKey(conversion.AnnotationTemplate))
	g.Expect(wf.Spec.Tasks).To(HaveLen(1))
	g.Expect(wf.Spec.Tasks[0]).To(Equal(tinkv2.WorkflowTask{
		Name:         "install",
		Target:       tinkv2.WorkflowTaskTarget{HardwareRef: &tinkv2.SimpleReference{Name: wfHardware}},
		RenderPolicy: tinkv2.RenderPolicyOnCreate,
		TaskRef:      &tinkv2.SimpleReference{Name: "machine-1-install"},
		Boot:         &tinkv2.Boot{NetbootPolicy: tinkv2.NetbootPolicyEnabledDuringTask},
	}))
	g.Expect(wf.Spec.Vars).To(HaveKeyWithValue("device_1", wfAgent))

	// The Workflow's task runs on the Hardware's Agent, which CAPT set to the ID it has always used.
	stored := &tinkv2.Hardware{}
	g.Expect(scope.tinkerbellClient.Get(scope.ctx, client.ObjectKeyFromObject(hw), stored)).To(Succeed())
	g.Expect(stored.Spec.Agent).To(Equal(&tinkv2.Agent{ID: wfAgent}))
}

func Test_createWorkflow_runs_a_mixed_list_in_order(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	shared := sharedTask("shared", wfNamespace)
	scope := workflowTestScope(g, hw, shared)
	scope.tinkerbellMachine.Spec.Tasks = []infrastructurev1.MachineTask{
		inlineTask("a"), refTask("shared", "shared"), inlineTask("b"),
	}

	g.Expect(scope.createWorkflow(hw)).To(Succeed())

	g.Expect(taskRefs(getWorkflow(g, scope))).To(Equal([]tinkv2.SimpleReference{
		{Name: "machine-1-a"},
		{Name: "shared"},
		{Name: "machine-1-b"},
	}))

	g.Expect(scope.removeDependencies()).To(Succeed())

	remaining := listTasks(g, scope)
	g.Expect(remaining).To(HaveLen(1), "the inline Tasks go with the machine")
	g.Expect(remaining[0].Name).To(Equal("shared"))
	g.Expect(remaining[0].Labels).To(BeEmpty(), "a referenced Task is never labelled")
	g.Expect(remaining[0].Spec).To(Equal(shared.Spec), "a referenced Task is never changed")
}

func Test_createTaskWorkflow_missing_ref_creates_nothing(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	scope := workflowTestScope(g, hw)
	scope.tinkerbellMachine.Spec.Tasks = []infrastructurev1.MachineTask{inlineTask("a"), refTask("missing", "missing")}

	err := scope.createWorkflow(hw)
	g.Expect(errors.Is(err, ErrTaskNotFound)).To(BeTrue(), "got %v", err)
	g.Expect(err.Error()).To(ContainSubstring("tink/missing"))

	g.Expect(listTasks(g, scope)).To(BeEmpty())
	g.Expect(apierrors.IsNotFound(scope.tinkerbellClient.Get(scope.ctx, machineKey(), &tinkv2.Workflow{}))).To(BeTrue())
}

func Test_createTaskWorkflow_conflicting_task(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	scope := workflowTestScope(g, hw, sharedTask("machine-1-a", wfNamespace))
	scope.tinkerbellMachine.Spec.Tasks = []infrastructurev1.MachineTask{inlineTask("a")}

	err := scope.createWorkflow(hw)
	g.Expect(errors.Is(err, ErrTaskConflict)).To(BeTrue(), "got %v", err)
	g.Expect(apierrors.IsNotFound(scope.tinkerbellClient.Get(scope.ctx, machineKey(), &tinkv2.Workflow{}))).To(BeTrue())
}

func Test_createWorkflow_tasks_from_the_cluster_and_annotation(t *testing.T) {
	t.Parallel()

	t.Run("cluster", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		hw := workflowTestHardware(false)
		scope := workflowTestScope(g, hw)
		scope.tinkerbellCluster.Spec.Tasks = []infrastructurev1.MachineTask{inlineTask("a")}

		g.Expect(scope.createWorkflow(hw)).To(Succeed())
		g.Expect(taskRefs(getWorkflow(g, scope))).To(Equal([]tinkv2.SimpleReference{{Name: "machine-1-a"}}))
	})

	t.Run("hardware annotation", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		hw := workflowTestHardware(true)
		hw.Annotations = map[string]string{HardwareTaskRefsAnnotation: "shared"}
		scope := workflowTestScope(g, hw, sharedTask("shared", wfNamespace))
		scope.tinkerbellMachine.Spec.BootOptions = infrastructurev1.BootOptions{BootMode: infrastructurev1.BootModeNetboot}

		g.Expect(scope.createWorkflow(hw)).To(Succeed())

		wf := getWorkflow(g, scope)
		g.Expect(taskRefs(wf)).To(Equal([]tinkv2.SimpleReference{{Name: "shared"}}))
		g.Expect(wf.Spec.Tasks[0].Boot).To(Equal(&tinkv2.Boot{Method: tinkv2.BootMethodNetboot, NetbootPolicy: tinkv2.NetbootPolicyEnabledDuringTask}))
	})
}

func Test_createTaskWorkflow_uses_the_tinkerbell_client(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	scope := workflowTestScope(g)
	scope.tinkerbellClient = newHardwareTestClient(g, hw, sharedTask("shared", wfNamespace))
	scope.externalTinkerbell = true
	scope.tinkerbellMachine.Spec.Tasks = []infrastructurev1.MachineTask{inlineTask("a"), refTask("shared", "shared")}

	g.Expect(scope.createWorkflow(hw)).To(Succeed())

	g.Expect(getWorkflow(g, scope).Spec.Tasks).To(HaveLen(2))
	g.Expect(listTasks(g, scope)).To(HaveLen(2))

	managementTasks := &tinkv2.TaskList{}
	g.Expect(scope.client.List(scope.ctx, managementTasks)).To(Succeed())
	g.Expect(managementTasks.Items).To(BeEmpty())
	g.Expect(apierrors.IsNotFound(scope.client.Get(scope.ctx, machineKey(), &tinkv2.Workflow{}))).To(BeTrue())
}

func Test_reconcile_reports_a_workflow_that_does_not_render(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	wf := &tinkv2.Workflow{ObjectMeta: metav1.ObjectMeta{Name: wfMachine, Namespace: wfNamespace}}
	wf.Status.Conditions = []metav1.Condition{{
		Type:    tinkv2.TemplateRenderedSuccess,
		Status:  metav1.ConditionFalse,
		Reason:  tinkv2.ReasonRenderFailed,
		Message: "boom",
	}}
	scope := workflowTestScope(g, hw, wf)

	err := scope.reconcile(hw)
	g.Expect(errors.Is(err, errWorkflowNotRendered)).To(BeTrue(), "got %v", err)
	g.Expect(err.Error()).To(ContainSubstring("boom"))
}

// An entry's bootMode needs a BMC: Tinkerbell fails the Workflow on Hardware without one, so
// CAPT names those entries for a warning.
func Test_bootModesWithoutBMC(t *testing.T) {
	t.Parallel()

	tasks := []infrastructurev1.MachineTask{inlineTask("netboot"), inlineTask("toggle"), refTask("plain", "shared")}
	tasks[0].BootOptions = &infrastructurev1.TaskBootOptions{ToggleNetboot: true, BootMode: infrastructurev1.BootModeNetboot}
	tasks[1].BootOptions = &infrastructurev1.TaskBootOptions{ToggleNetboot: true}

	g := NewWithT(t)
	g.Expect(bootModesWithoutBMC(workflowTestHardware(false), tasks)).To(Equal([]string{"netboot"}))
	g.Expect(bootModesWithoutBMC(workflowTestHardware(true), tasks)).To(BeEmpty())
}

// recordedEvents drains the events the scope's fake recorder holds, as "Type Reason message".
func recordedEvents(scope *machineReconcileScope) []string {
	rec, ok := scope.recorder.(*record.FakeRecorder)
	if !ok {
		return nil
	}

	var out []string

	for {
		select {
		case e := <-rec.Events:
			out = append(out, e)
		default:
			return out
		}
	}
}

// Each problem a Task source can have is recorded on the TinkerbellMachine, where the user
// looks, and not only in the controller's logs.
func Test_task_source_problems_are_recorded_on_the_machine(t *testing.T) {
	t.Parallel()

	withRefs := func(scope *machineReconcileScope) {
		scope.tinkerbellMachine.Spec.Tasks = []infrastructurev1.MachineTask{refTask("missing", "missing")}
	}

	for _, tt := range []struct {
		name       string
		bmc        bool
		clusterRef string
		objects    []client.Object
		setup      func(*machineReconcileScope, *tinkv2.Hardware)
		want       string
	}{
		{
			name:  "missing reference",
			setup: func(s *machineReconcileScope, _ *tinkv2.Hardware) { withRefs(s) },
			want:  "Warning TaskNotFound",
		},
		{
			name:    "taken inline name",
			objects: []client.Object{sharedTask("machine-1-a", wfNamespace)},
			setup: func(s *machineReconcileScope, _ *tinkv2.Hardware) {
				s.tinkerbellMachine.Spec.Tasks = []infrastructurev1.MachineTask{inlineTask("a")}
			},
			want: "Warning TaskConflict",
		},
		{
			name: "machine boot options ignored",
			bmc:  true,
			setup: func(s *machineReconcileScope, _ *tinkv2.Hardware) {
				s.tinkerbellMachine.Spec.BootOptions = infrastructurev1.BootOptions{BootMode: infrastructurev1.BootModeNetboot}
				s.tinkerbellMachine.Spec.Tasks = []infrastructurev1.MachineTask{inlineTask("a")}
				s.tinkerbellMachine.Spec.Tasks[0].BootOptions = &infrastructurev1.TaskBootOptions{ToggleNetboot: true}
			},
			want: "Warning BootOptionsIgnored",
		},
		{
			name: "boot mode without a BMC",
			setup: func(s *machineReconcileScope, _ *tinkv2.Hardware) {
				s.tinkerbellMachine.Spec.Tasks = []infrastructurev1.MachineTask{inlineTask("a")}
				s.tinkerbellMachine.Spec.Tasks[0].BootOptions = &infrastructurev1.TaskBootOptions{BootMode: infrastructurev1.BootModeNetboot}
			},
			want: "Warning BootModeWithoutBMC",
		},
		{
			name:       "cluster template without tasks",
			clusterRef: "legacy",
			setup:      func(*machineReconcileScope, *tinkv2.Hardware) {},
			want:       "Warning TemplateNotTranslated",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			hw := workflowTestHardware(tt.bmc)
			scope := workflowTestScope(g, append(tt.objects, hw)...)
			if tt.clusterRef != "" {
				scope.tinkerbellCluster.Annotations = map[string]string{infrastructurev1.AnnotationTemplateRef: tt.clusterRef}
			}

			tt.setup(scope, hw)
			// The setup may change the Hardware, which createWorkflow reads back when it patches it.
			g.Expect(scope.tinkerbellClient.Update(scope.ctx, hw)).To(Succeed())

			_ = scope.createWorkflow(hw)
			g.Expect(recordedEvents(scope)).To(ContainElement(HavePrefix(tt.want)))
		})
	}
}

func Test_reconcile_records_a_workflow_that_does_not_render(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	wf := &tinkv2.Workflow{ObjectMeta: metav1.ObjectMeta{Name: wfMachine, Namespace: wfNamespace}}
	wf.Status.Conditions = []metav1.Condition{{Type: tinkv2.TemplateRenderedSuccess, Status: metav1.ConditionFalse, Reason: tinkv2.ReasonRenderFailed, Message: "boom"}}
	scope := workflowTestScope(g, hw, wf)

	g.Expect(scope.reconcile(hw)).NotTo(Succeed())
	g.Expect(recordedEvents(scope)).To(ContainElement(SatisfyAll(HavePrefix("Warning WorkflowNotRendered"), ContainSubstring("boom"))))
}

func Test_createTaskWorkflow_records_a_task_it_cannot_read(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	scope := workflowTestScope(g, hw)
	scope.tinkerbellClient = fake.NewClientBuilder().WithScheme(hardwareTestScheme(g)).WithObjects(hw).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if _, ok := obj.(*tinkv2.Task); ok && key.Name == "shared" {
					return apierrors.NewForbidden(tinkv2.GroupVersion.WithResource("tasks").GroupResource(), key.Name, errors.New("no access"))
				}

				return c.Get(ctx, key, obj, opts...)
			},
		}).Build()
	scope.tinkerbellMachine.Spec.Tasks = []infrastructurev1.MachineTask{refTask("shared", "shared")}

	err := scope.createWorkflow(hw)
	g.Expect(apierrors.IsForbidden(err)).To(BeTrue(), "got %v", err)
	g.Expect(recordedEvents(scope)).To(ContainElement(SatisfyAll(HavePrefix("Warning TaskNotReadable"), ContainSubstring("tink/shared"))))
}

func Test_createTaskWorkflow_reports_every_missing_ref(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	scope := workflowTestScope(g, hw)
	scope.tinkerbellMachine.Spec.Tasks = []infrastructurev1.MachineTask{
		refTask("first", "missing-a"), inlineTask("x"), refTask("second", "missing-b"),
	}

	err := scope.createWorkflow(hw)
	g.Expect(errors.Is(err, ErrTaskNotFound)).To(BeTrue(), "got %v", err)
	g.Expect(err.Error()).To(SatisfyAll(ContainSubstring("tink/missing-a"), ContainSubstring("tink/missing-b")))

	var notFound []string

	for _, e := range recordedEvents(scope) {
		if strings.HasPrefix(e, "Warning TaskNotFound") {
			notFound = append(notFound, e)
		}
	}

	g.Expect(notFound).To(HaveLen(2))
	g.Expect(listTasks(g, scope)).To(BeEmpty())
}

// A Task CAPT created for a machine is deleted with that machine, and with this machine's own
// cleanup, so a taskRef to one is refused: CAPT never deletes a Task someone references.
func Test_createTaskWorkflow_refuses_a_reference_to_a_machine_task(t *testing.T) {
	t.Parallel()

	for _, owner := range []string{wfMachine, "machine-2"} {
		t.Run(owner, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			managed := sharedTask(owner+"-old", wfNamespace)
			managed.Labels = map[string]string{LabelMachineName: owner, LabelMachineNamespace: wfNamespace}

			hw := workflowTestHardware(false)
			scope := workflowTestScope(g, hw, managed)
			scope.tinkerbellMachine.Spec.Tasks = []infrastructurev1.MachineTask{inlineTask("a"), refTask("old", managed.Name)}

			err := scope.createWorkflow(hw)
			g.Expect(errors.Is(err, ErrTaskManagedByCAPT)).To(BeTrue(), "got %v", err)
			g.Expect(recordedEvents(scope)).To(ContainElement(HavePrefix("Warning TaskManagedByCAPT")))

			remaining := listTasks(g, scope)
			g.Expect(remaining).To(HaveLen(1), "the referenced Task stays, and nothing is created")
			g.Expect(remaining[0].Name).To(Equal(managed.Name))
			g.Expect(apierrors.IsNotFound(scope.tinkerbellClient.Get(scope.ctx, machineKey(), &tinkv2.Workflow{}))).To(BeTrue())
		})
	}
}

func Test_createTaskWorkflow_needs_storage_devices(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	hw.Spec.StorageDevices = nil
	scope := workflowTestScope(g, hw)
	scope.tinkerbellMachine.Spec.Tasks = []infrastructurev1.MachineTask{inlineTask("a")}

	g.Expect(scope.createWorkflow(hw)).To(MatchError(ErrHardwareMissingDiskConfiguration))
	g.Expect(listTasks(g, scope)).To(BeEmpty())
}
