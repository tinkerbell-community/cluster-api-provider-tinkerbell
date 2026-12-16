/*
Copyright 2026 The Tinkerbell Authors.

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
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/machine"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/pkg/workflowref"
)

const (
	poolName           = "workers"
	poolDataSecretName = "workers-bootstrap-data"
	poolConfigName     = "workers-config"
	poolBootstrapData  = "machine:\n  kubelet:\n    extraArgs:\n      provider-id: PROVIDER_ID\n"
)

// poolMemberObjects returns a MachinePool member the way Cluster API creates it: the Machine
// names neither bootstrap data nor a version, both of which the MachinePool's template carries.
func poolMemberObjects(hardwareUUID string) []runtime.Object {
	poolLabels := map[string]string{
		clusterv1.ClusterNameLabel:     clusterName,
		clusterv1.MachinePoolNameLabel: poolName,
	}

	tm := validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID,
		testOptions{Labels: poolLabels})

	member := &clusterv1.Machine{
		ObjectMeta: metav1.ObjectMeta{Name: machineName, Namespace: clusterNamespace, Labels: poolLabels},
		Spec: clusterv1.MachineSpec{
			ClusterName: clusterName,
			Bootstrap:   clusterv1.Bootstrap{DataSecretName: ptr.To("")},
		},
	}

	pool := &clusterv1.MachinePool{
		ObjectMeta: metav1.ObjectMeta{
			Name:      poolName,
			Namespace: clusterNamespace,
			Labels:    map[string]string{clusterv1.ClusterNameLabel: clusterName},
		},
		Spec: clusterv1.MachinePoolSpec{
			ClusterName: clusterName,
			Template: clusterv1.MachineTemplateSpec{
				Spec: clusterv1.MachineSpec{
					ClusterName: clusterName,
					Version:     "v1.37.0",
					Bootstrap: clusterv1.Bootstrap{
						ConfigRef: clusterv1.ContractVersionedObjectReference{
							APIGroup: "bootstrap.cluster.x-k8s.io",
							Kind:     "TalosConfig",
							Name:     poolConfigName,
						},
						DataSecretName: ptr.To(poolDataSecretName),
					},
				},
			},
		},
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: poolDataSecretName, Namespace: clusterNamespace},
		Data:       map[string][]byte{"value": []byte(poolBootstrapData)},
	}

	return []runtime.Object{
		tm,
		member,
		pool,
		secret,
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
	}
}

// A MachinePool member is provisioned from the pool's bootstrap data, with its own provider ID.
func Test_Machine_reconciliation_of_a_machine_pool_member(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	cl := kubernetesClientWithObjects(t, poolMemberObjects(uuid.New().String()))

	_, err := reconcileMachineWithClient(cl, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	ctx := context.Background()

	hw := &tinkv2.Hardware{}
	g.Expect(cl.Get(ctx, types.NamespacedName{Name: hardwareName, Namespace: clusterNamespace}, hw)).To(Succeed())
	g.Expect(hw.Spec.Instance).NotTo(BeNil())
	g.Expect(hw.Spec.Instance.UserData).To(HaveValue(Equal(fmt.Sprintf(
		"machine:\n  kubelet:\n    extraArgs:\n      provider-id: tinkerbell://%s/%s\n", clusterNamespace, hardwareName))))

	wf := &tinkv2.Workflow{}
	g.Expect(cl.Get(ctx, types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}, wf)).To(Succeed(),
		"the member is provisioned like any other machine")

	tm := &infrastructurev1.TinkerbellMachine{}
	g.Expect(cl.Get(ctx, types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}, tm)).To(Succeed())
	g.Expect(tm.Spec.ProviderID).To(Equal(fmt.Sprintf("tinkerbell://%s/%s", clusterNamespace, hardwareName)))
}

// Until Cluster API records the pool's bootstrap data on its template, a member waits.
func Test_Machine_reconciliation_of_a_machine_pool_member_waits_for_bootstrap_data(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	objects := poolMemberObjects(uuid.New().String())
	for _, o := range objects {
		if pool, ok := o.(*clusterv1.MachinePool); ok {
			pool.Spec.Template.Spec.Bootstrap.DataSecretName = nil
		}
	}

	cl := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(cl, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	hw := &tinkv2.Hardware{}
	g.Expect(cl.Get(context.Background(), types.NamespacedName{Name: hardwareName, Namespace: clusterNamespace}, hw)).To(Succeed())
	g.Expect(hw.Labels).NotTo(HaveKey("v1alpha1.tinkerbell.org/ownerName"), "no Hardware is claimed without bootstrap data")
}

// deletingPoolMember marks the TinkerbellMachine among objects as being deleted while it holds
// its Hardware, and returns the objects without those drop reports true for.
func deletingPoolMember(objects []runtime.Object, drop func(runtime.Object) bool) []runtime.Object {
	kept := make([]runtime.Object, 0, len(objects))

	for _, o := range objects {
		if drop != nil && drop(o) {
			continue
		}

		switch o := o.(type) {
		case *infrastructurev1.TinkerbellMachine:
			o.Spec.HardwareName = hardwareName
			o.Finalizers = []string{infrastructurev1.MachineFinalizer}
			o.DeletionTimestamp = &metav1.Time{Time: time.Now()}
		case *tinkv2.Hardware:
			o.Annotations = map[string]string{machine.HardwareProvisionedAnnotation: "true"}
			o.Labels = map[string]string{
				machine.HardwareOwnerNameLabel:      tinkerbellMachineName,
				machine.HardwareOwnerNamespaceLabel: clusterNamespace,
			}
		}

		kept = append(kept, o)
	}

	return kept
}

// The deprovision Workflow of a MachinePool member renders the machine variables from the pool,
// which is where the member's bootstrap config is named.
func Test_Machine_deprovision_of_a_machine_pool_member_reads_the_pool(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	objects := deletingPoolMember(poolMemberObjects(uuid.New().String()), nil)
	for _, o := range objects {
		switch o := o.(type) {
		case *infrastructurev1.TinkerbellMachine:
			o.Spec.Deprovision = &infrastructurev1.Deprovision{Tasks: []infrastructurev1.MachineTask{{
				Name:       "wipe",
				TaskInline: &infrastructurev1.TaskSpec{Actions: []infrastructurev1.TaskAction{{Name: "wipe", Image: "alpine"}}},
			}}}
		case *tinkv2.Hardware:
			o.Spec.BMC = &tinkv2.HardwareBMC{Connection: rufiov2.Connection{Host: "10.0.0.1"}}
		}
	}

	cl := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(cl, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	wf := &tinkv2.Workflow{}
	g.Expect(cl.Get(context.Background(), types.NamespacedName{Name: tinkerbellMachineName + "-deprovision", Namespace: clusterNamespace}, wf)).To(Succeed())
	g.Expect(wf.Spec.Vars).To(HaveKeyWithValue(workflowref.MachineName, machineName))
	g.Expect(wf.Spec.Vars).To(HaveKeyWithValue(workflowref.BootstrapConfigName, poolConfigName))
}

// A member outlives neither its MachinePool nor its missing bootstrap data: deleting it waits for
// neither.
func Test_Machine_deletion_of_a_machine_pool_member_without_its_pool(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	objects := deletingPoolMember(poolMemberObjects(uuid.New().String()), func(o runtime.Object) bool {
		_, isPool := o.(*clusterv1.MachinePool)

		return isPool
	})

	cl := kubernetesClientWithObjects(t, objects)

	// Deleting may take more than one reconcile.
	g.Eventually(func() bool {
		_, err := reconcileMachineWithClient(cl, tinkerbellMachineName, clusterNamespace)
		g.Expect(err).NotTo(HaveOccurred())

		tm := &infrastructurev1.TinkerbellMachine{}
		err = cl.Get(context.Background(), types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}, tm)

		return apierrors.IsNotFound(err)
	}, "2s", "10ms").Should(BeTrue())
}
