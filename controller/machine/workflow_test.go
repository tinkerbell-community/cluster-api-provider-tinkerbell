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

package machine //nolint:testpackage

import (
	"context"
	"testing"

	"github.com/go-logr/logr"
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
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

const (
	wfMachine   = "machine-1"
	wfNamespace = "tink"
	wfHardware  = "hw-1"
	wfAgent     = "52:54:00:00:00:01"
)

// talosTasks is a tasks list shaped like CAPT's Talos install: the image streamed to the first
// disk, the machine configuration written as user data, then a reboot.
func talosTasks() []infrastructurev1.MachineTask {
	return []infrastructurev1.MachineTask{{
		Name: "talos",
		TaskInline: &infrastructurev1.TaskSpec{
			Volumes: []infrastructurev1.TaskVolume{"/dev:/dev", "/lib/firmware:/lib/firmware:ro"},
			Actions: []infrastructurev1.TaskAction{{
				Name:           "stream-image",
				Image:          "quay.io/tinkerbell/actions/image2disk:latest",
				TimeoutSeconds: ptr.To[int64](600),
				Env: map[string]string{
					"IMG_URL":    "http://10.1.1.11:8080/metal-amd64.raw.zst",
					"DEST_DISK":  "{{(index .hardware.spec.storageDevices 0).name}}",
					"COMPRESSED": "true",
				},
			}, {
				Name:           "write-config",
				Image:          "ghcr.io/sidero-community/actions/talos2disk:latest",
				TimeoutSeconds: ptr.To[int64](300),
				Env: map[string]string{
					"DEST_DISK": "{{(index .hardware.spec.storageDevices 0).name}}",
					"USER_DATA": "{{.hardware.spec.instance.userData}}",
					"WORKER":    "{{.workflow.spec.vars.device_1}}",
				},
			}, {
				Name:       "reboot",
				Image:      "ghcr.io/jacobweinstock/waitdaemon:latest",
				Command:    "reboot",
				Namespaces: infrastructurev1.TaskNamespaces{PID: "host"},
			}},
		},
	}}
}

func workflowTestHardware(withBMC bool) *tinkv2.Hardware {
	hw := &tinkv2.Hardware{
		ObjectMeta: metav1.ObjectMeta{Name: wfHardware, Namespace: wfNamespace},
		Spec: tinkv2.HardwareSpec{
			StorageDevices:    []tinkv2.StorageDevice{{Name: "/dev/sda"}},
			Instance:          &tinkv2.Instance{LookupID: wfAgent},
			NetworkInterfaces: tinkv2.NetworkInterfaces{wfAgent: {}},
		},
	}

	if withBMC {
		hw.Spec.BMC = &tinkv2.HardwareBMC{Connection: rufiov2.Connection{Host: "10.0.0.10"}}
	}

	return hw
}

// workflowTestScope returns a scope for a machine without tasks, in the namespace of its
// Hardware (so CAPT sets owner references, as it does locally in the same namespace).
func workflowTestScope(g Gomega, objects ...client.Object) *machineReconcileScope {
	machine := &infrastructurev1.TinkerbellMachine{
		ObjectMeta: metav1.ObjectMeta{Name: wfMachine, Namespace: wfNamespace, UID: "machine-1-uid"},
		Status:     infrastructurev1.TinkerbellMachineStatus{TargetNamespace: wfNamespace},
	}
	cl := newHardwareTestClient(g, objects...)

	return &machineReconcileScope{
		ctx:               context.Background(),
		log:               logr.Discard(),
		client:            cl,
		tinkerbellClient:  cl,
		scheme:            hardwareTestScheme(g),
		tinkerbellMachine: machine,
		tinkerbellCluster: &infrastructurev1.TinkerbellCluster{},
		recorder:          record.NewFakeRecorder(100),
		machine: &clusterv1.Machine{
			ObjectMeta: metav1.ObjectMeta{Name: wfMachine, Namespace: wfNamespace},
			Spec: clusterv1.MachineSpec{
				ClusterName: "cluster-1",
				Bootstrap: clusterv1.Bootstrap{ConfigRef: clusterv1.ContractVersionedObjectReference{
					APIGroup: "bootstrap.cluster.x-k8s.io", Kind: "TalosConfig", Name: "machine-1-config",
				}},
			},
		},
	}
}

func machineKey() types.NamespacedName {
	return types.NamespacedName{Name: wfMachine, Namespace: wfNamespace}
}

func getWorkflow(g Gomega, scope *machineReconcileScope) *tinkv2.Workflow {
	wf := &tinkv2.Workflow{}
	g.Expect(scope.tinkerbellClient.Get(scope.ctx, machineKey(), wf)).To(Succeed(), "Expected the Workflow to be created")

	return wf
}

func listTasks(g Gomega, scope *machineReconcileScope) []tinkv2.Task {
	tasks := &tinkv2.TaskList{}
	g.Expect(scope.tinkerbellClient.List(scope.ctx, tasks, client.InNamespace(wfNamespace))).To(Succeed())

	return tasks.Items
}

// expectOwnedByMachine asserts obj is owned by the machine as every object CAPT creates for it.
func expectOwnedByMachine(g Gomega, scope *machineReconcileScope, obj client.Object) {
	g.Expect(obj.GetLabels()).To(HaveKeyWithValue(LabelMachineName, wfMachine))
	g.Expect(obj.GetLabels()).To(HaveKeyWithValue(LabelMachineNamespace, wfNamespace))
	g.Expect(metav1.IsControlledBy(obj, scope.tinkerbellMachine)).To(BeTrue(), "Expected the machine to control %s", obj.GetName())
}

// Test_workflowTemplateData asserts the Workflow's hardwareMap carries the hardware
// identifier and nothing else. Which operating system image a machine gets is not the
// infrastructure provider's concern: a template reads that from the Hardware object itself.
func Test_workflowTemplateData(t *testing.T) {
	t.Parallel()

	scope := &machineReconcileScope{
		tinkerbellMachine: &infrastructurev1.TinkerbellMachine{
			ObjectMeta: metav1.ObjectMeta{Name: "myMachine", Namespace: "myNamespace"},
		},
	}

	cases := map[string]struct {
		spec tinkv2.HardwareSpec
		want string
	}{
		"the_lookup_id_where_v1alpha1_metadata_instance_id_converts_to": {
			spec: tinkv2.HardwareSpec{
				Agent:    &tinkv2.Agent{ID: "52:54:00:00:00:01"},
				Instance: &tinkv2.Instance{LookupID: "de:ad:be:ef:00:01"},
			},
			want: "de:ad:be:ef:00:01",
		},
		"the_agent_id_when_there_is_no_lookup_id": {
			spec: tinkv2.HardwareSpec{Agent: &tinkv2.Agent{ID: "52:54:00:00:00:01"}, Instance: &tinkv2.Instance{}},
			want: "52:54:00:00:00:01",
		},
		"the_agent_id_when_there_is_no_instance": {
			spec: tinkv2.HardwareSpec{Agent: &tinkv2.Agent{ID: "52:54:00:00:00:01"}},
			want: "52:54:00:00:00:01",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			hw := &tinkv2.Hardware{
				ObjectMeta: metav1.ObjectMeta{Name: "myHardware", Namespace: "myNamespace"},
				Spec:       tc.spec,
			}

			g.Expect(scope.workflowTemplateData(hw)).To(Equal(map[string]string{"device_1": tc.want}))
		})
	}
}

// A machine's tasks run natively: CAPT creates its inline Tasks, owned by the machine, and a
// Workflow that runs them.
func Test_createWorkflow_runs_the_machine_tasks(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	scope := workflowTestScope(g, hw)
	scope.tinkerbellMachine.Spec.Tasks = talosTasks()

	g.Expect(scope.createWorkflow(hw)).To(Succeed())

	tasks := listTasks(g, scope)
	g.Expect(tasks).To(HaveLen(1))

	task := tasks[0]
	want := taskSpec(scope.tinkerbellMachine.Spec.Tasks[0].TaskInline)
	g.Expect(task.Name).To(Equal(wfMachine+"-talos"), "Tasks are named <machine>-<entry>")
	g.Expect(task.Spec).To(Equal(want), "task spec (-want +got):\n%s", cmp.Diff(want, task.Spec))
	g.Expect(task.Annotations).NotTo(HaveKey(conversion.AnnotationTemplate))
	expectOwnedByMachine(g, scope, &task)

	g.Expect(task.Spec.Actions).To(HaveLen(3))
	g.Expect(task.Spec.Actions[0].Env).To(HaveKeyWithValue("DEST_DISK", "{{(index .hardware.spec.storageDevices 0).name}}"))
	g.Expect(task.Spec.Actions[1].Env).To(HaveKeyWithValue("WORKER", "{{.workflow.spec.vars.device_1}}"))
	g.Expect(task.Spec.Actions[2].Command).To(Equal("reboot"))
	g.Expect(task.Spec.Actions[2].Namespaces.PID).To(Equal("host"))

	wf := getWorkflow(g, scope)
	g.Expect(wf.Annotations).NotTo(HaveKey(conversion.AnnotationTemplate))
	g.Expect(wf.Annotations).NotTo(HaveKey(conversion.AnnotationV1Alpha1), "the conversion annotation is the webhook's")

	// The vars hold the hardware identifier and the machine variables.
	g.Expect(wf.Spec.Vars).To(HaveKeyWithValue("device_1", wfAgent))
	g.Expect(wf.Spec.Vars).To(HaveKeyWithValue("hardware_name", wfHardware))
	g.Expect(wf.Spec.Vars).To(HaveKeyWithValue("machine_name", wfMachine))

	wantSpec := tinkv2.WorkflowSpec{
		TaskInputs: tinkv2.TaskInputs{Vars: wf.Spec.Vars},
		Tasks: []tinkv2.WorkflowTask{{
			Name:         "talos",
			Target:       tinkv2.WorkflowTaskTarget{HardwareRef: &tinkv2.SimpleReference{Name: wfHardware}},
			RenderPolicy: tinkv2.RenderPolicyOnCreate,
			TaskRef:      &tinkv2.SimpleReference{Name: wfMachine + "-talos"},
			Boot:         &tinkv2.Boot{NetbootPolicy: tinkv2.NetbootPolicyEnabledDuringTask},
		}},
	}
	g.Expect(wf.Spec).To(Equal(wantSpec), "workflow spec (-want +got):\n%s", cmp.Diff(wantSpec, wf.Spec))
	expectOwnedByMachine(g, scope, wf)
}

// Without any tasks, at any level, no Workflow is created and the error says so.
func Test_createWorkflow_without_tasks(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	scope := workflowTestScope(g, hw)

	g.Expect(scope.createWorkflow(hw)).To(MatchError(ErrNoTasksFound))
	g.Expect(listTasks(g, scope)).To(BeEmpty())
	g.Expect(apierrors.IsNotFound(scope.tinkerbellClient.Get(scope.ctx, machineKey(), &tinkv2.Workflow{}))).To(BeTrue())
}

// Boot options carry over to the Workflow's first task.
func Test_createWorkflow_keeps_the_boot_options(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		options infrastructurev1.BootOptions
		want    *tinkv2.Boot
	}{
		"netboot": {
			options: infrastructurev1.BootOptions{BootMode: infrastructurev1.BootModeNetboot},
			want:    &tinkv2.Boot{Method: tinkv2.BootMethodNetboot, NetbootPolicy: tinkv2.NetbootPolicyEnabledDuringTask},
		},
		"isoboot": {
			options: infrastructurev1.BootOptions{BootMode: infrastructurev1.BootModeIsoboot, ISOURL: "http://smee:7171/iso/hook.iso"},
			want: &tinkv2.Boot{
				Method: tinkv2.BootMethodISOBoot, NetbootPolicy: tinkv2.NetbootPolicyEnabledDuringTask,
				ISOBoot: &tinkv2.ISOBoot{URL: "http://smee:7171/iso/52-54-00-00-00-01/hook.iso"},
			},
		},
		"customboot": {
			options: infrastructurev1.BootOptions{
				BootMode: infrastructurev1.BootModeCustomboot,
				Customboot: &infrastructurev1.TaskCustomboot{
					PreOperations: []infrastructurev1.BMCOperations{
						{PowerAction: ptr.To(infrastructurev1.PowerActionHardOff)},
						{BootDevice: &infrastructurev1.BMCBootDeviceConfig{Name: infrastructurev1.BootDevicePXE, EFIBoot: true}},
						{PowerAction: ptr.To(infrastructurev1.PowerActionOn)},
					},
					PostOperations: []infrastructurev1.BMCOperations{{PowerAction: ptr.To(infrastructurev1.PowerActionHardOff)}},
				},
			},
			want: &tinkv2.Boot{
				Method: tinkv2.BootMethodCustomBoot, NetbootPolicy: tinkv2.NetbootPolicyEnabledDuringTask,
				CustomBoot: &tinkv2.CustomBoot{
					PreOperations: []rufiov2.Operation{
						{Power: ptr.To(rufiov2.PowerOperationOff)},
						{BootDevice: &rufiov2.BootDeviceOperation{Name: rufiov2.BootDevicePXE, Mode: rufiov2.BootDeviceModeUEFI}},
						{Power: ptr.To(rufiov2.PowerOperationOn)},
					},
					PostOperations: []rufiov2.Operation{{Power: ptr.To(rufiov2.PowerOperationOff)}},
				},
			},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			hw := workflowTestHardware(true)
			scope := workflowTestScope(g, hw)
			scope.tinkerbellMachine.Spec.Tasks = talosTasks()
			scope.tinkerbellMachine.Spec.BootOptions = tc.options

			g.Expect(scope.createWorkflow(hw)).To(Succeed())

			wf := getWorkflow(g, scope)
			g.Expect(wf.Spec.Tasks).To(HaveLen(1))
			g.Expect(wf.Spec.Tasks[0].Boot).To(Equal(tc.want), "boot (-want +got):\n%s", cmp.Diff(tc.want, wf.Spec.Tasks[0].Boot))
		})
	}
}

// A Task of the name the machine's Task would get, which is not the machine's, is left alone, and
// the machine gets no Workflow.
func Test_createWorkflow_refuses_when_a_task_name_is_taken(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	foreign := &tinkv2.Task{
		ObjectMeta: metav1.ObjectMeta{Name: wfMachine + "-talos", Namespace: wfNamespace},
		Spec:       tinkv2.TaskSpec{Actions: []tinkv2.Action{{Name: "theirs", Image: "alpine"}}},
	}
	scope := workflowTestScope(g, hw, foreign)
	scope.tinkerbellMachine.Spec.Tasks = talosTasks()

	g.Expect(scope.createWorkflow(hw)).To(MatchError(ErrTaskConflict))

	got := &tinkv2.Task{}
	g.Expect(scope.tinkerbellClient.Get(scope.ctx, client.ObjectKeyFromObject(foreign), got)).To(Succeed())
	g.Expect(got.Spec).To(Equal(foreign.Spec), "a Task that is not the machine's is not CAPT's to change")
	g.Expect(apierrors.IsNotFound(scope.tinkerbellClient.Get(scope.ctx, machineKey(), &tinkv2.Workflow{}))).To(BeTrue())
}

// Recreating a machine's Workflow (it was deleted, or creating it failed after the Tasks were
// created) brings the machine's Tasks in line with its tasks and removes stale ones.
func Test_createWorkflow_replaces_tasks_left_by_an_earlier_attempt(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	labels := map[string]string{LabelMachineName: wfMachine, LabelMachineNamespace: wfNamespace}
	stale := &tinkv2.Task{
		ObjectMeta: metav1.ObjectMeta{Name: wfMachine + "-talos", Namespace: wfNamespace, Labels: labels},
		Spec:       tinkv2.TaskSpec{Actions: []tinkv2.Action{{Name: "stale", Image: "alpine"}}},
	}
	gone := &tinkv2.Task{
		ObjectMeta: metav1.ObjectMeta{Name: wfMachine + "-old", Namespace: wfNamespace, Labels: labels},
		Spec:       tinkv2.TaskSpec{Actions: []tinkv2.Action{{Name: "old", Image: "alpine"}}},
	}
	hw := workflowTestHardware(false)
	scope := workflowTestScope(g, hw, stale, gone)
	scope.tinkerbellMachine.Spec.Tasks = talosTasks()

	g.Expect(scope.createWorkflow(hw)).To(Succeed())

	want := taskSpec(scope.tinkerbellMachine.Spec.Tasks[0].TaskInline)

	tasks := listTasks(g, scope)
	g.Expect(tasks).To(HaveLen(1), "the Task the machine no longer has is removed")
	g.Expect(tasks[0].Name).To(Equal(stale.Name))
	g.Expect(tasks[0].Spec).To(Equal(want))
}

func Test_createWorkflow_requires_storage_devices(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	hw.Spec.StorageDevices = nil
	scope := workflowTestScope(g, hw)
	scope.tinkerbellMachine.Spec.Tasks = talosTasks()

	g.Expect(scope.createWorkflow(hw)).To(MatchError(ErrHardwareMissingDiskConfiguration))
	g.Expect(listTasks(g, scope)).To(BeEmpty())
	g.Expect(apierrors.IsNotFound(scope.tinkerbellClient.Get(scope.ctx, machineKey(), &tinkv2.Workflow{}))).To(BeTrue())
}

// CAPT follows a Workflow through its Succeeded condition, which summarizes it: absent or Unknown
// until it finishes, then True or False, with reason TimedOut when it ran out of time.
func Test_reconcile_follows_the_workflow_state(t *testing.T) {
	t.Parallel()

	succeeded := func(status metav1.ConditionStatus, reason string) *metav1.Condition {
		return &metav1.Condition{Type: tinkv2.WorkflowConditionSucceeded, Status: status, Reason: reason}
	}

	cases := map[string]struct {
		condition *metav1.Condition
		wantErr   error
		wantReady bool
	}{
		"not_started": {},
		"pending":     {condition: succeeded(metav1.ConditionUnknown, tinkv2.ReasonPending)},
		"running":     {condition: succeeded(metav1.ConditionUnknown, tinkv2.ReasonRunning)},
		// A failed attempt is recreated rather than reported as an error; see retry_test.go.
		"failed":      {condition: succeeded(metav1.ConditionFalse, tinkv2.ReasonActionFailed)},
		"boot_failed": {condition: succeeded(metav1.ConditionFalse, tinkv2.ReasonBootFailed)},
		"timed_out":   {condition: succeeded(metav1.ConditionFalse, tinkv2.ReasonTimedOut)},
		"succeeded":   {condition: succeeded(metav1.ConditionTrue, tinkv2.ReasonSucceeded), wantReady: true},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			hw := workflowTestHardware(false)
			wf := &tinkv2.Workflow{
				ObjectMeta: metav1.ObjectMeta{Name: wfMachine, Namespace: wfNamespace},
			}
			if tc.condition != nil {
				wf.Status.StartTime = &metav1.Time{}
				wf.Status.Conditions = []metav1.Condition{*tc.condition}
			}
			scope := workflowTestScope(g, hw, wf)

			stored := &tinkv2.Hardware{}
			g.Expect(scope.tinkerbellClient.Get(scope.ctx, client.ObjectKeyFromObject(hw), stored)).To(Succeed())

			err := scope.reconcile(stored)
			if tc.wantErr != nil {
				g.Expect(err).To(MatchError(tc.wantErr))
			} else {
				g.Expect(err).NotTo(HaveOccurred())
			}

			g.Expect(scope.tinkerbellMachine.Status.Ready).To(Equal(tc.wantReady))

			persisted := &tinkv2.Hardware{}
			g.Expect(scope.tinkerbellClient.Get(scope.ctx, client.ObjectKeyFromObject(hw), persisted)).To(Succeed())

			if tc.wantReady {
				g.Expect(persisted.Annotations).To(HaveKeyWithValue(HardwareProvisionedAnnotation, "true"))
			} else {
				g.Expect(persisted.Annotations).NotTo(HaveKey(HardwareProvisionedAnnotation))
			}
		})
	}
}

// Deleting a machine removes everything CAPT created for it to provision: the Workflow, its
// Tasks.
func Test_removeDependencies_removes_the_workflow_and_tasks(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	labels := map[string]string{LabelMachineName: wfMachine, LabelMachineNamespace: wfNamespace}
	objects := []client.Object{
		&tinkv2.Task{ObjectMeta: metav1.ObjectMeta{Name: wfMachine + "-talos", Namespace: wfNamespace, Labels: labels}},
		&tinkv2.Task{ObjectMeta: metav1.ObjectMeta{Name: "someone-elses", Namespace: wfNamespace}},
		&tinkv2.Workflow{ObjectMeta: metav1.ObjectMeta{Name: wfMachine, Namespace: wfNamespace, Labels: labels}},
	}
	scope := workflowTestScope(g, objects...)

	g.Expect(scope.removeDependencies()).To(Succeed())

	g.Expect(apierrors.IsNotFound(scope.tinkerbellClient.Get(scope.ctx, machineKey(), &tinkv2.Workflow{}))).To(BeTrue())

	tasks := listTasks(g, scope)
	g.Expect(tasks).To(HaveLen(1))
	g.Expect(tasks[0].Name).To(Equal("someone-elses"), "only the machine's Tasks are removed")
}

// Giving up is reported once, however often the machine is reconciled afterwards.
func Test_retry_limit_is_reported_once(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hw := workflowTestHardware(false)
	wf := &tinkv2.Workflow{
		ObjectMeta: metav1.ObjectMeta{Name: wfMachine, Namespace: wfNamespace},
		Status:     withAction(statusFor(workflowFailed), "install", "image2disk", tinkv2.ActionStateFailed, ""),
	}
	scope := workflowTestScope(g, hw, wf)
	scope.tinkerbellMachine.Status.ProvisioningAttempts = DefaultMaxProvisioningAttempts

	stored := &tinkv2.Hardware{}
	g.Expect(scope.tinkerbellClient.Get(scope.ctx, client.ObjectKeyFromObject(hw), stored)).To(Succeed())

	recorder, ok := scope.recorder.(*record.FakeRecorder)
	g.Expect(ok).To(BeTrue())

	g.Expect(scope.reconcile(stored)).To(Succeed())
	g.Expect(recorder.Events).To(Receive(ContainSubstring("giving up")))

	g.Expect(scope.reconcile(stored)).To(Succeed())
	g.Expect(recorder.Events).NotTo(Receive(), "the second reconcile reports nothing new")
}
