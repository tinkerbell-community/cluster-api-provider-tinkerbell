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

package machine_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/util/conditions"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/machine"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/pkg/workflowref"
)

// machineWithWorkflowState reconciles a machine whose Hardware is available and whose Workflow is
// in the given state, and returns the TinkerbellMachine afterwards and the reconcile error.
func machineWithWorkflowState(t *testing.T, mutate func(wf *tinkv2.Workflow)) (*infrastructurev1.TinkerbellMachine, error) {
	t.Helper()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	wf := validWorkflow(tinkerbellMachineName, clusterNamespace)
	mutate(wf)

	cl := kubernetesClientWithObjects(t, []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
		wf,
	})

	_, err := reconcileMachineWithClient(cl, tinkerbellMachineName, clusterNamespace)

	return getTinkerbellMachine(g, cl), err
}

func getTinkerbellMachine(g Gomega, cl client.Client) *infrastructurev1.TinkerbellMachine {
	tm := &infrastructurev1.TinkerbellMachine{}
	key := types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}
	g.Expect(cl.Get(context.Background(), key, tm)).To(Succeed())

	return tm
}

func TestReconcileSetsNoHardwareAvailable(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	cl := kubernetesClientWithObjects(t, []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, uuid.New().String()),
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	})

	_, err := reconcileMachineWithClient(cl, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).To(HaveOccurred(), "a machine without Hardware still fails its reconcile")

	tm := getTinkerbellMachine(g, cl)
	selected := conditions.Get(tm, infrastructurev1.HardwareSelectedCondition)
	g.Expect(selected).NotTo(BeNil())
	g.Expect(selected.Status).To(Equal(metav1.ConditionFalse))
	g.Expect(selected.Reason).To(Equal(infrastructurev1.NoHardwareAvailableReason))

	ready := conditions.Get(tm, clusterv1.ReadyCondition)
	g.Expect(ready).NotTo(BeNil())
	g.Expect(ready.Status).To(Equal(metav1.ConditionFalse))
}

func TestReconcileReportsWorkflowProgress(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	tm, err := machineWithWorkflowState(t, func(wf *tinkv2.Workflow) {
		wf.Status.Metadata.Workflow.State = tinkv2.StateRunning
		wf.Status.Metadata.Task = tinkv2.Metadata{Name: "install", State: tinkv2.StateRunning}
		wf.Status.Metadata.Action = tinkv2.Metadata{Name: "image2disk", State: tinkv2.StateRunning}
	})
	g.Expect(err).NotTo(HaveOccurred())

	selected := conditions.Get(tm, infrastructurev1.HardwareSelectedCondition)
	g.Expect(selected).NotTo(BeNil())
	g.Expect(selected.Status).To(Equal(metav1.ConditionTrue))

	provisioned := conditions.Get(tm, infrastructurev1.ProvisionedCondition)
	g.Expect(provisioned).NotTo(BeNil())
	g.Expect(provisioned.Status).To(Equal(metav1.ConditionFalse))
	g.Expect(provisioned.Reason).To(Equal(infrastructurev1.WorkflowRunningReason))
	g.Expect(provisioned.Message).To(And(ContainSubstring("install"), ContainSubstring("image2disk")))

	ready := conditions.Get(tm, clusterv1.ReadyCondition)
	g.Expect(ready).NotTo(BeNil())
	g.Expect(ready.Status).To(Equal(metav1.ConditionFalse))
}

func TestReconcileReportsFailedAction(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	tm, _ := machineWithWorkflowState(t, func(wf *tinkv2.Workflow) {
		wf.Status.Metadata.Workflow.State = tinkv2.StateFailed
		wf.Status.Metadata.Task = tinkv2.Metadata{Name: "install", State: tinkv2.StateFailed}
		wf.Status.Metadata.Action = tinkv2.Metadata{Name: "image2disk", State: tinkv2.StateFailed, Message: "disk not found"}
	})

	provisioned := conditions.Get(tm, infrastructurev1.ProvisionedCondition)
	g.Expect(provisioned).NotTo(BeNil())
	g.Expect(provisioned.Status).To(Equal(metav1.ConditionFalse))
	g.Expect(provisioned.Reason).To(Equal(infrastructurev1.WorkflowFailedReason))
	g.Expect(provisioned.Message).To(ContainSubstring("disk not found"))
}

func TestReadySummaryFollowsProvisioned(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	tm, err := machineWithWorkflowState(t, func(wf *tinkv2.Workflow) {
		wf.Status.Metadata.Workflow.State = tinkv2.StateSuccess
	})
	g.Expect(err).NotTo(HaveOccurred())

	provisioned := conditions.Get(tm, infrastructurev1.ProvisionedCondition)
	g.Expect(provisioned).NotTo(BeNil())
	g.Expect(provisioned.Status).To(Equal(metav1.ConditionTrue))

	// No pool is configured, so the absent IPAddressClaimed condition does not hold Ready back.
	g.Expect(conditions.Get(tm, infrastructurev1.IPAddressClaimedCondition)).To(BeNil())

	ready := conditions.Get(tm, clusterv1.ReadyCondition)
	g.Expect(ready).NotTo(BeNil())
	g.Expect(ready.Status).To(Equal(metav1.ConditionTrue))
}

func TestMachineReportsHardwareFailureDomain(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	hw := validHardware(hardwareName, hardwareUUID, hardwareIP)
	hw.Labels = map[string]string{machine.FailureDomainLabel: "rack-a"}

	wf := validWorkflow(tinkerbellMachineName, clusterNamespace)
	wf.Status.Metadata.Workflow.State = tinkv2.StateRunning

	cl := kubernetesClientWithObjects(t, []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		hw,
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
		wf,
	})

	_, err := reconcileMachineWithClient(cl, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	// The Machine asked for no failure domain; the Hardware's is reported anyway.
	g.Expect(getTinkerbellMachine(g, cl).Status.FailureDomain).To(Equal("rack-a"))
}

func TestDeprovisionWorkflowCarriesMachineVariables(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	tm := validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID)
	tm.Spec.HardwareName = hardwareName
	tm.Spec.Deprovision = &infrastructurev1.Deprovision{Tasks: []infrastructurev1.MachineTask{{
		Name:       "wipe",
		TaskInline: &tinkv2.TaskSpec{Actions: []tinkv2.Action{{Name: "wipe", Image: "alpine"}}},
	}}}
	tm.Finalizers = []string{infrastructurev1.MachineFinalizer}
	tm.DeletionTimestamp = &metav1.Time{Time: time.Now()}

	hw := validHardware(hardwareName, hardwareUUID, hardwareIP)
	hw.Annotations = map[string]string{machine.HardwareProvisionedAnnotation: "true"}
	hw.Labels = map[string]string{machine.HardwareOwnerNameLabel: tinkerbellMachineName, machine.HardwareOwnerNamespaceLabel: clusterNamespace}
	hw.Spec.BMC = &tinkv2.BMC{Connection: &rufiov2.Connection{Host: "10.0.0.1"}}

	cl := kubernetesClientWithObjects(t, []runtime.Object{
		tm,
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		hw,
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	})

	_, err := reconcileMachineWithClient(cl, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	wf := &tinkv2.Workflow{}
	g.Expect(cl.Get(context.Background(), types.NamespacedName{Name: tinkerbellMachineName + "-deprovision", Namespace: clusterNamespace}, wf)).To(Succeed())
	g.Expect(wf.Spec.Globals).NotTo(BeNil())
	g.Expect(wf.Spec.Globals.TemplateMap).To(HaveKeyWithValue(workflowref.MachineName, machineName))
}
