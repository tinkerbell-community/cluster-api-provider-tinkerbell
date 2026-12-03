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
	"testing"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/cluster-api/util/conditions"
	"sigs.k8s.io/cluster-api/util/patch"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// waitingForPowerOff matches the errors deletion returns while the power-off Job runs.
func waitingForPowerOff() OmegaMatcher {
	return Or(ContainSubstring("job.bmc"), ContainSubstring("bmc job"))
}

const (
	dpNamespace = "dp"
	dpMachine   = "dp-machine"
	dpHardware  = "dp-hardware"
)

type deprovisionCase struct {
	withoutBMC     bool
	notProvisioned bool
	withWorkflow   bool          // a deprovision Workflow already exists
	workflowState  tinkv2.State  // in this state
	startedAgo     time.Duration // and was started this long ago, when set
	foreignWF      bool          // the Workflow with the deprovision name belongs to another machine
}

func deprovisionScope(t *testing.T, tc deprovisionCase) *machineReconcileScope {
	t.Helper()
	g := NewWithT(t)

	tm := &infrastructurev1.TinkerbellMachine{
		ObjectMeta: metav1.ObjectMeta{
			Name: dpMachine, Namespace: dpNamespace, UID: "dp-uid",
			Finalizers:        []string{infrastructurev1.MachineFinalizer},
			DeletionTimestamp: &metav1.Time{Time: time.Now()},
		},
		Status: infrastructurev1.TinkerbellMachineStatus{TargetNamespace: dpNamespace},
	}
	tm.Spec.HardwareName = dpHardware
	tm.Spec.Deprovision = &infrastructurev1.Deprovision{Tasks: []infrastructurev1.MachineTask{inlineTask("wipe")}, TimeoutSeconds: 900}

	hw := &tinkv2.Hardware{
		ObjectMeta: metav1.ObjectMeta{
			Name: dpHardware, Namespace: dpNamespace,
			Labels:     map[string]string{HardwareOwnerNameLabel: dpMachine, HardwareOwnerNamespaceLabel: dpNamespace},
			Finalizers: []string{infrastructurev1.MachineFinalizer},
		},
		Spec: tinkv2.HardwareSpec{
			StorageDevices:    []tinkv2.StorageDevice{{Name: "/dev/sda"}},
			NetworkInterfaces: tinkv2.NetworkInterfaces{"00:00:00:00:00:01": {}},
			Instance:          &tinkv2.Instance{Userdata: ptr.To("cluster PKI")},
		},
	}
	if !tc.withoutBMC {
		hw.Spec.BMC = &tinkv2.BMC{Connection: &rufiov2.Connection{Host: "10.0.0.1"}}
	}

	if !tc.notProvisioned {
		hw.Annotations = map[string]string{HardwareProvisionedAnnotation: "true"}
	}

	objects := []client.Object{tm, hw}

	if tc.startedAgo > 0 {
		tm.Annotations = map[string]string{DeprovisionStartedAnnotation: time.Now().Add(-tc.startedAgo).UTC().Format(time.RFC3339)}
	}

	if tc.withWorkflow {
		labels := map[string]string{LabelMachineName: dpMachine, LabelMachineNamespace: dpNamespace}
		if tc.foreignWF {
			labels = map[string]string{LabelMachineName: dpMachine + "-deprovision", LabelMachineNamespace: dpNamespace}
		}
		objects = append(objects,
			&tinkv2.Workflow{
				ObjectMeta: metav1.ObjectMeta{Name: dpMachine + "-deprovision", Namespace: dpNamespace, Labels: labels},
				Status: tinkv2.WorkflowStatus{Metadata: tinkv2.WorkflowMetadata{
					Workflow: tinkv2.Metadata{State: tc.workflowState},
					Action:   tinkv2.Metadata{Name: "wipe-action", Message: "wipefs: device busy"},
				}},
			},
			&tinkv2.Task{ObjectMeta: metav1.ObjectMeta{Name: dpMachine + "-deprovision-wipe", Namespace: dpNamespace, Labels: labels}},
		)
	}

	cl := newHardwareTestClient(g, objects...)

	stored := &infrastructurev1.TinkerbellMachine{}
	g.Expect(cl.Get(context.Background(), client.ObjectKeyFromObject(tm), stored)).To(Succeed())

	helper, err := patch.NewHelper(stored, cl)
	g.Expect(err).NotTo(HaveOccurred())

	return &machineReconcileScope{
		ctx:               context.Background(),
		log:               logr.Discard(),
		client:            cl,
		tinkerbellClient:  cl,
		scheme:            hardwareTestScheme(g),
		tinkerbellMachine: stored,
		tinkerbellCluster: &infrastructurev1.TinkerbellCluster{},
		patchHelper:       helper,
		recorder:          record.NewFakeRecorder(100),
	}
}

func dpGet(g Gomega, scope *machineReconcileScope, name string, obj client.Object) bool {
	err := scope.tinkerbellClient.Get(context.Background(), types.NamespacedName{Name: name, Namespace: dpNamespace}, obj)
	if apierrors.IsNotFound(err) {
		return false
	}

	g.Expect(err).NotTo(HaveOccurred())

	return true
}

func TestDeprovisionRunsTasksBeforePowerOff(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	scope := deprovisionScope(t, deprovisionCase{})
	g.Expect(scope.DeleteMachineWithDependencies()).To(Succeed())

	wf := &tinkv2.Workflow{}
	g.Expect(dpGet(g, scope, dpMachine+"-deprovision", wf)).To(BeTrue(), "the deprovision Workflow is created")
	g.Expect(wf.Spec.Tasks).To(HaveLen(1))
	g.Expect(wf.Spec.Tasks[0].TaskRef.Name).To(Equal(dpMachine + "-deprovision-wipe"))
	g.Expect(wf.Spec.TimeoutSeconds).To(Equal(ptr.To[int64](900)))
	g.Expect(dpGet(g, scope, dpMachine+"-deprovision-wipe", &tinkv2.Task{})).To(BeTrue())

	hw := &tinkv2.Hardware{}
	g.Expect(dpGet(g, scope, dpHardware, hw)).To(BeTrue())
	g.Expect(hw.Spec.Instance.Userdata).To(BeNil(), "the user data goes before the machine boots anything else")
	g.Expect(hw.Labels).To(HaveKey(HardwareOwnerNameLabel), "the Hardware is held until the deprovision is done")

	g.Expect(dpGet(g, scope, dpMachine+"-poweroff", &rufiov2.Job{})).To(BeFalse(), "not powered off yet")
	g.Expect(scope.tinkerbellMachine.Annotations).To(HaveKey(DeprovisionStartedAnnotation), "the start is recorded for CAPT's own timeout")
	g.Expect(scope.requeueAfter).To(BeNumerically(">", 0), "deletion polls the deprovision Workflow")

	deleting := conditions.Get(scope.tinkerbellMachine, infrastructurev1.DeletingCondition)
	g.Expect(deleting).NotTo(BeNil())
	g.Expect(deleting.Reason).To(Equal(infrastructurev1.DeprovisioningHardwareReason))

	// A second pass while the Workflow runs keeps it and its Task.
	g.Expect(scope.DeleteMachineWithDependencies()).To(Succeed())
	g.Expect(dpGet(g, scope, dpMachine+"-deprovision-wipe", &tinkv2.Task{})).To(BeTrue())
}

func TestDeprovisionSuccessContinuesDeletion(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	scope := deprovisionScope(t, deprovisionCase{withWorkflow: true, workflowState: tinkv2.StateSuccess})

	// Powering off is waited for with an error, as before.
	g.Expect(scope.DeleteMachineWithDependencies()).To(MatchError(waitingForPowerOff()))

	g.Expect(dpGet(g, scope, dpMachine+"-deprovision", &tinkv2.Workflow{})).To(BeFalse(), "the deprovision Workflow is removed")
	g.Expect(dpGet(g, scope, dpMachine+"-deprovision-wipe", &tinkv2.Task{})).To(BeFalse())
	g.Expect(dpGet(g, scope, dpMachine+"-poweroff", &rufiov2.Job{})).To(BeTrue())
	g.Expect(scope.tinkerbellMachine.Annotations).To(HaveKeyWithValue(DeprovisionResultAnnotation, deprovisionSucceeded))

	hw := &tinkv2.Hardware{}
	g.Expect(dpGet(g, scope, dpHardware, hw)).To(BeTrue())
	g.Expect(hw.Annotations).NotTo(HaveKey(HardwareDeprovisionFailedAnnotation))

	// The next pass does not deprovision again although the Hardware is still provisioned.
	g.Expect(scope.DeleteMachineWithDependencies()).To(MatchError(waitingForPowerOff()))
	g.Expect(dpGet(g, scope, dpMachine+"-deprovision", &tinkv2.Workflow{})).To(BeFalse())
}

func TestDeprovisionFailureQuarantinesHardware(t *testing.T) {
	t.Parallel()

	for name, state := range map[string]tinkv2.State{"failed": tinkv2.StateFailed, "timed_out": tinkv2.StateTimeout} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			scope := deprovisionScope(t, deprovisionCase{withWorkflow: true, workflowState: state})
			g.Expect(scope.DeleteMachineWithDependencies()).To(MatchError(waitingForPowerOff()), "deletion goes on")

			hw := &tinkv2.Hardware{}
			g.Expect(dpGet(g, scope, dpHardware, hw)).To(BeTrue())
			g.Expect(hw.Annotations).To(HaveKeyWithValue(HardwareDeprovisionFailedAnnotation, ContainSubstring("wipefs: device busy")))
			g.Expect(dpGet(g, scope, dpMachine+"-poweroff", &rufiov2.Job{})).To(BeTrue())
			g.Expect(scope.tinkerbellMachine.Annotations).To(HaveKeyWithValue(DeprovisionResultAnnotation, deprovisionFailed))
			recorder, ok := scope.recorder.(*record.FakeRecorder)
			g.Expect(ok).To(BeTrue())
			g.Expect(recorder.Events).To(Receive(ContainSubstring("Deprovision")))
		})
	}
}

func TestDeprovisionSkippedWithoutBMC(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	scope := deprovisionScope(t, deprovisionCase{withoutBMC: true})
	g.Expect(scope.DeleteMachineWithDependencies()).To(Succeed())

	g.Expect(dpGet(g, scope, dpMachine+"-deprovision", &tinkv2.Workflow{})).To(BeFalse())

	hw := &tinkv2.Hardware{}
	g.Expect(dpGet(g, scope, dpHardware, hw)).To(BeTrue())
	g.Expect(hw.Labels).NotTo(HaveKey(HardwareOwnerNameLabel), "the Hardware is released")
	g.Expect(controllerutil.ContainsFinalizer(scope.tinkerbellMachine, infrastructurev1.MachineFinalizer)).To(BeFalse())
}

func TestDeprovisionSkippedWhenNeverProvisioned(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	scope := deprovisionScope(t, deprovisionCase{notProvisioned: true})
	g.Expect(scope.DeleteMachineWithDependencies()).To(MatchError(waitingForPowerOff()))

	g.Expect(dpGet(g, scope, dpMachine+"-deprovision", &tinkv2.Workflow{})).To(BeFalse())
	g.Expect(dpGet(g, scope, dpMachine+"-poweroff", &rufiov2.Job{})).To(BeTrue())
}

func TestDeprovisionTimesOutByCAPTsClock(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// Tinkerbell starts a Workflow's own timeout only once an action runs; a machine that never
	// boots into the installer would otherwise hold deletion forever.
	scope := deprovisionScope(t, deprovisionCase{withWorkflow: true, workflowState: tinkv2.StatePending, startedAgo: 1000 * time.Second})
	g.Expect(scope.DeleteMachineWithDependencies()).To(MatchError(waitingForPowerOff()))

	hw := &tinkv2.Hardware{}
	g.Expect(dpGet(g, scope, dpHardware, hw)).To(BeTrue())
	g.Expect(hw.Annotations).To(HaveKeyWithValue(HardwareDeprovisionFailedAnnotation, ContainSubstring("900")))
	g.Expect(dpGet(g, scope, dpMachine+"-poweroff", &rufiov2.Job{})).To(BeTrue())
}

func TestDeprovisionRequeuesWhileWaiting(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	scope := deprovisionScope(t, deprovisionCase{withWorkflow: true, workflowState: tinkv2.StatePending, startedAgo: 10 * time.Second})
	g.Expect(scope.DeleteMachineWithDependencies()).To(Succeed())

	g.Expect(scope.requeueAfter).To(And(BeNumerically(">", 0), BeNumerically("<=", 30*time.Second)))

	hw := &tinkv2.Hardware{}
	g.Expect(dpGet(g, scope, dpHardware, hw)).To(BeTrue())
	g.Expect(hw.Annotations).NotTo(HaveKey(HardwareDeprovisionFailedAnnotation))
}

func TestDeprovisionLeavesAnotherMachinesWorkflowAlone(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// A machine named <m>-deprovision owns a provisioning Workflow with exactly that name.
	scope := deprovisionScope(t, deprovisionCase{withWorkflow: true, workflowState: tinkv2.StateSuccess, foreignWF: true})
	g.Expect(scope.DeleteMachineWithDependencies()).To(MatchError(waitingForPowerOff()))

	g.Expect(dpGet(g, scope, dpMachine+"-deprovision", &tinkv2.Workflow{})).To(BeTrue(), "another machine's Workflow is not deleted")

	hw := &tinkv2.Hardware{}
	g.Expect(dpGet(g, scope, dpHardware, hw)).To(BeTrue())
	g.Expect(hw.Annotations).To(HaveKey(HardwareDeprovisionFailedAnnotation), "its success says nothing about this Hardware")
}
