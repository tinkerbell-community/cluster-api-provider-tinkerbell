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

package machine_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	ipamv1 "sigs.k8s.io/cluster-api/api/ipam/v1beta2"
	"sigs.k8s.io/cluster-api/util/conditions"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/tinkerbell/tinkerbell/api/conversion"
	tinkv1 "github.com/tinkerbell/tinkerbell/api/v1alpha1/tinkerbell"
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/machine"
)

const (
	machineName           = "myMachineName"
	tinkerbellMachineName = "myTinkerbellMachineName"
	clusterName           = "myClusterName"
	clusterNamespace      = "myClusterNamespace"
	hardwareIP            = "1.1.1.1"
	hardwareName          = "myHardwareName"
	hardwareMAC           = "52:54:00:00:00:01"
)

func notImplemented(t *testing.T) {
	t.Helper()
	t.Parallel()

	// t.Fatalf("not implemented")
	t.Skip("not implemented")
}

type testOptions struct {
	// Labels allow providing labels for the machine
	Labels           map[string]string
	HardwareAffinity *infrastructurev1.HardwareAffinity
}

//nolint:unparam
func validTinkerbellMachine(name, namespace, machineName, hardwareUUID string, options ...testOptions) *infrastructurev1.TinkerbellMachine {
	m := &infrastructurev1.TinkerbellMachine{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			UID:       types.UID(hardwareUUID),
			OwnerReferences: []metav1.OwnerReference{
				{
					APIVersion: "cluster.x-k8s.io/v1beta1",
					Kind:       "Machine",
					Name:       machineName,
					UID:        types.UID(hardwareUUID),
				},
			},
		},
	}

	for _, o := range options {
		for k, v := range o.Labels {
			if m.Labels == nil {
				m.Labels = map[string]string{}
			}

			m.Labels[k] = v
		}

		if o.HardwareAffinity != nil {
			m.Spec.HardwareAffinity = o.HardwareAffinity
		}
	}

	return m
}

//nolint:unparam
func validCluster(name, namespace string) *clusterv1.Cluster {
	return &clusterv1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: clusterv1.ClusterSpec{
			InfrastructureRef: clusterv1.ContractVersionedObjectReference{
				Name: name,
			},
		},
	}
}

//nolint:unparam
func validTinkerbellCluster(name, namespace string) *infrastructurev1.TinkerbellCluster {
	tinkCluster := &infrastructurev1.TinkerbellCluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:       name,
			Namespace:  namespace,
			Finalizers: []string{infrastructurev1.ClusterFinalizer},
			OwnerReferences: []metav1.OwnerReference{
				{
					APIVersion: "cluster.x-k8s.io/v1beta1",
					Kind:       "Cluster",
					Name:       name,
				},
			},
		},
		Spec: infrastructurev1.TinkerbellClusterSpec{
			ControlPlaneEndpoint: &clusterv1.APIEndpoint{
				Host: hardwareIP,
				Port: 6443,
			},
			TemplateInline: "version: \"0.1\"\nname: test\nglobal_timeout: 6000\ntasks:\n  - name: \"test\"\n    worker: \"{{.device_1}}\"\n    actions:\n      - name: \"stream image\"\n        image: quay.io/tinkerbell/actions/oci2disk\n        timeout: 600\n        environment:\n          IMG_URL: https://example.com/image.gz\n          DEST_DISK: /dev/sda\n          COMPRESSED: true\n",
		},
		Status: infrastructurev1.TinkerbellClusterStatus{
			Ready: true,
			Initialization: &infrastructurev1.TinkerbellClusterInitializationStatus{
				Provisioned: ptr.To[bool](true),
			},
		},
	}

	return tinkCluster
}

//nolint:unparam
func validMachine(name, namespace, clusterName string) *clusterv1.Machine {
	return &clusterv1.Machine{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels: map[string]string{
				clusterv1.ClusterNameLabel: clusterName,
			},
		},
		Spec: clusterv1.MachineSpec{
			ClusterName: clusterName,
			Version:     "1.19.4",
			Bootstrap: clusterv1.Bootstrap{
				DataSecretName: ptr.To[string](name),
			},
		},
	}
}

//nolint:unparam
func validSecret(name, namespace string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Data: map[string][]byte{
			"value": []byte("not nil bootstrap data"),
		},
	}
}

func validHardware(name, uuid, ip string, options ...testOptions) *tinkv2.Hardware {
	hw := &tinkv2.Hardware{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: clusterNamespace,
			UID:       types.UID(uuid),
		},
		Spec: tinkv2.HardwareSpec{
			StorageDevices: []tinkv2.StorageDevice{
				{
					Name: "/dev/sda",
				},
			},
			NetworkInterfaces: tinkv2.NetworkInterfaces{
				hardwareMAC: {
					IPAM: &tinkv2.IPAM{
						IPv4: &tinkv2.IPConfig{
							Address: ip,
						},
					},
					Netboot: &tinkv2.Netboot{},
				},
			},
			Instance: &tinkv2.Instance{
				LookupID: ip,
			},
		},
	}

	for _, o := range options {
		for k, v := range o.Labels {
			if hw.Labels == nil {
				hw.Labels = map[string]string{}
			}

			hw.Labels[k] = v
		}
	}

	return hw
}

func validTemplate(name, namespace string) *tinkv1.Template {
	tmpl := `version: "0.1"
name: ubuntu_provisioning
global_timeout: 6000
tasks:
  - name: "os-installation"
	worker: "{{.device_1}}"
	volumes:
	  - /dev:/dev
	  - /dev/console:/dev/console
	  - /lib/firmware:/lib/firmware:ro
	actions:
	  - name: "disk-wipe"
		image: disk-wipe
		timeout: 90`

	return &tinkv1.Template{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: tinkv1.TemplateSpec{
			Data: &tmpl,
		},
	}
}

//nolint:unparam
func validWorkflow(name, namespace string) *tinkv2.Workflow {
	return &tinkv2.Workflow{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name,
			Namespace:   namespace,
			Annotations: map[string]string{conversion.AnnotationTemplate: name},
		},
		Status: tinkv2.WorkflowStatus{
			StartTime: &metav1.Time{},
			Conditions: []metav1.Condition{{
				Type:   tinkv2.WorkflowConditionSucceeded,
				Status: metav1.ConditionTrue,
				Reason: tinkv2.ReasonSucceeded,
			}},
			Tasks: []tinkv2.WorkflowTaskStatus{{
				Name:  name,
				State: tinkv2.WorkflowTaskStateSucceeded,
				Actions: []tinkv2.ActionStatus{{
					Action: tinkv2.Action{Name: name},
					State:  tinkv2.ActionStateSucceeded,
				}},
			}},
		},
	}
}

// expectNativeWorkflow asserts that CAPT created the machine's Workflow to run, natively, the
// v1alpha2 Tasks data converts to, and no v1alpha1 Template.
func expectNativeWorkflow(g Gomega, cl client.Client, data string) {
	ctx := context.Background()
	key := types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}

	conv, err := conversion.ConvertTemplate(data, nil)
	g.Expect(err).NotTo(HaveOccurred(), "the test template must convert")

	tpl := &tinkv1.Template{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace}}
	want := conversion.TemplateTasks(tpl, conv)

	workflow := &tinkv2.Workflow{}
	g.Expect(cl.Get(ctx, key, workflow)).To(Succeed(), "Expected workflow to be created")
	g.Expect(workflow.Spec.Tasks).To(HaveLen(len(want)))

	for i := range want {
		task := &tinkv2.Task{}
		g.Expect(cl.Get(ctx, client.ObjectKeyFromObject(&want[i]), task)).To(Succeed(), "Expected Task %s to be created", want[i].Name)
		g.Expect(task.Spec).To(Equal(want[i].Spec), "Task %s, diff: %s", task.Name, cmp.Diff(want[i].Spec, task.Spec))
		g.Expect(workflow.Spec.Tasks[i].TaskRef).To(Equal(&tinkv2.SimpleReference{Name: task.Name}))
	}

	g.Expect(apierrors.IsNotFound(cl.Get(ctx, key, &tinkv1.Template{}))).To(BeTrue(), "Expected no Template for a template that converts")
}

func kubernetesClientWithObjects(t *testing.T, objects []runtime.Object) client.Client {
	t.Helper()
	g := NewWithT(t)

	scheme := testScheme(g)

	objs := []client.Object{
		&infrastructurev1.TinkerbellMachine{},
		&infrastructurev1.TinkerbellCluster{},
		&ipamv1.IPAddressClaim{},
	}

	return fake.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(objects...).WithStatusSubresource(objs...).Build()
}

type hardwarePatchConflictClient struct {
	client.Client
}

func (c *hardwarePatchConflictClient) Patch(
	ctx context.Context,
	obj client.Object,
	patch client.Patch,
	opts ...client.PatchOption,
) error {
	if _, ok := obj.(*tinkv2.Hardware); ok {
		return apierrors.NewConflict(
			schema.GroupResource{Group: tinkv2.GroupVersion.Group, Resource: "hardware"},
			obj.GetName(),
			fmt.Errorf("forced Hardware claim conflict"),
		)
	}

	if err := c.Client.Patch(ctx, obj, patch, opts...); err != nil {
		return fmt.Errorf("patching non-Hardware object: %w", err)
	}

	return nil
}

func testScheme(g Gomega) *runtime.Scheme {
	scheme := runtime.NewScheme()

	g.Expect(controller.AddToSchemeTinkerbell(scheme)).To(Succeed(), "Adding Tinkerbell objects to scheme should succeed")
	g.Expect(infrastructurev1.AddToScheme(scheme)).To(Succeed(), "Adding Tinkerbell CAPI objects to scheme should succeed")
	g.Expect(clusterv1.AddToScheme(scheme)).To(Succeed(), "Adding CAPI objects to scheme should succeed")
	g.Expect(ipamv1.AddToScheme(scheme)).To(Succeed(), "Adding CAPI IPAM objects to scheme should succeed")
	g.Expect(corev1.AddToScheme(scheme)).To(Succeed(), "Adding Core V1 objects to scheme should succeed")

	return scheme
}

func Test_Machine_reconciliation_with_available_hardware(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()

	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred(), "Unexpected reconciliation error")

	ctx := context.Background()

	globalResourceName := types.NamespacedName{
		Name:      tinkerbellMachineName,
		Namespace: clusterNamespace,
	}

	// The cluster's template converts to v1alpha2, so the Workflow runs its Tasks natively and
	// there is no v1alpha1 Template.
	t.Run("creates_tasks", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		expectNativeWorkflow(g, client, validTinkerbellCluster(clusterName, clusterNamespace).Spec.TemplateInline)

		task := &tinkv2.Task{}
		g.Expect(client.Get(ctx, types.NamespacedName{Name: tinkerbellMachineName + "-test", Namespace: clusterNamespace}, task)).
			To(Succeed(), "Expected the template task to be created as <machine>-<task>")

		// Owner reference is required to make use of Kubernetes GC for removing dependent objects, so if
		// machine gets force-removed, the tasks will be cleaned up.
		t.Run("with_owner_reference_set", func(t *testing.T) { //nolint:paralleltest
			g := NewWithT(t)

			g.Expect(task.ObjectMeta.OwnerReferences).NotTo(BeEmpty(), "Expected at least one owner reference to be set")

			g.Expect(task.ObjectMeta.OwnerReferences[0].UID).To(BeEquivalentTo(types.UID(hardwareUUID)),
				"Expected owner reference UID to match hardwareUUID")
		})
	})

	t.Run("creates_workflow", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		workflow := &tinkv2.Workflow{}

		g.Expect(client.Get(ctx, globalResourceName, workflow)).To(Succeed(), "Expected workflow to be created")

		// Owner reference is required to make use of Kubernetes GC for removing dependent objects, so if
		// machine gets force-removed, workflow will be cleaned up.
		t.Run("with_owner_reference_set", func(t *testing.T) { //nolint:paralleltest
			g := NewWithT(t)

			g.Expect(workflow.ObjectMeta.OwnerReferences).NotTo(BeEmpty(), "Expected at least one owner reference to be set")

			g.Expect(workflow.ObjectMeta.OwnerReferences[0].Name).To(BeEquivalentTo(tinkerbellMachineName),
				"Expected owner reference name to match tinkerbellMachine name")
		})
	})

	namespacedName := types.NamespacedName{
		Name:      tinkerbellMachineName,
		Namespace: clusterNamespace,
	}

	updatedMachine := &infrastructurev1.TinkerbellMachine{}
	g.Expect(client.Get(ctx, namespacedName, updatedMachine)).To(Succeed())

	// From https://cluster-api.sigs.k8s.io/developer/providers/machine-infrastructure.html#normal-resource.
	t.Run("sets_provider_id_with_selected_hardware_id", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		g.Expect(updatedMachine.Spec.ProviderID).To(Equal(fmt.Sprintf("tinkerbell://%s/%s", clusterNamespace, hardwareName)),
			"Expected ProviderID field to include hardwareUUID")
	})

	// From https://cluster-api.sigs.k8s.io/developer/providers/machine-infrastructure.html#normal-resource.
	t.Run("sets_tinkerbell_finalizer", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		g.Expect(updatedMachine.ObjectMeta.Finalizers).NotTo(BeEmpty(), "Expected at least one finalizer to be set")
	})

	// From https://cluster-api.sigs.k8s.io/developer/providers/machine-infrastructure.html#normal-resource.
	t.Run("sets_tinkerbell_machine_IP_address", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		g.Expect(updatedMachine.Status.Addresses).NotTo(BeEmpty(), "Expected at least one IP address to be populated")

		g.Expect(updatedMachine.Status.Addresses[0].Address).To(BeEquivalentTo(hardwareIP),
			"Expected first IP address to be %q", hardwareIP)
	})

	// So it becomes unavailable for other clusters.
	t.Run("sets_ownership_label_on_selected_hardware", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		hardwareNamespacedName := types.NamespacedName{
			Name:      hardwareName,
			Namespace: clusterNamespace,
		}

		updatedHardware := &tinkv2.Hardware{}
		g.Expect(client.Get(ctx, hardwareNamespacedName, updatedHardware)).To(Succeed())

		g.Expect(updatedHardware.ObjectMeta.Labels).To(
			HaveKeyWithValue(machine.HardwareOwnerNameLabel, tinkerbellMachineName),
			"Expected owner name label to be set on Hardware")

		g.Expect(updatedHardware.ObjectMeta.Labels).To(
			HaveKeyWithValue(machine.HardwareOwnerNamespaceLabel, clusterNamespace),
			"Expected owner namespace label to be set on Hardware")
	})

	// Ensure idempotency of reconcile operation. E.g. we shouldn't try to create the template with the same name
	// on every iteration.
	t.Run("succeeds_when_executed_twice", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
		g.Expect(err).NotTo(HaveOccurred(), "Unexpected reconciliation error")
	})

	// Status should be updated on every run.
	//
	// Don't execute this test in parallel, as we reset status here.
	t.Run("refreshes_status_when_machine_is_already_provisioned", func(t *testing.T) { //nolint:paralleltest
		updatedMachine.Status.Addresses = nil
		g := NewWithT(t)

		g.Expect(client.Update(context.Background(), updatedMachine)).To(Succeed())
		_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
		g.Expect(err).NotTo(HaveOccurred())

		updatedMachine = &infrastructurev1.TinkerbellMachine{}
		g.Expect(client.Get(ctx, namespacedName, updatedMachine)).To(Succeed())
		g.Expect(updatedMachine.Status.Addresses).NotTo(BeEmpty(), "Machine status should be updated on every reconciliation")
	})

	t.Run("netboot_is_not_updated", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		hardwareNamespacedName := types.NamespacedName{
			Name:      hardwareName,
			Namespace: clusterNamespace,
		}

		updatedHardware := &tinkv2.Hardware{}
		g.Expect(client.Get(ctx, hardwareNamespacedName, updatedHardware)).To(Succeed())

		if diff := cmp.Diff(updatedHardware.Spec.NetworkInterfaces[hardwareMAC].Netboot, &tinkv2.Netboot{}); diff != "" {
			t.Error(diff)
		}
	})
}

// Once the Hardware is claimed by the Machine, subsequent reconciles must not write it
// again: an unnecessary write adds avoidable conflict opportunities for other writers.
func Test_Machine_reconciliation_does_not_rewrite_already_claimed_hardware(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()

	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred(), "Unexpected reconciliation error")

	ctx := context.Background()

	hardwareNamespacedName := types.NamespacedName{
		Name:      hardwareName,
		Namespace: clusterNamespace,
	}

	claimedHardware := &tinkv2.Hardware{}
	g.Expect(client.Get(ctx, hardwareNamespacedName, claimedHardware)).To(Succeed())

	_, err = reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred(), "Unexpected reconciliation error")

	reclaimedHardware := &tinkv2.Hardware{}
	g.Expect(client.Get(ctx, hardwareNamespacedName, reclaimedHardware)).To(Succeed())

	g.Expect(reclaimedHardware.ResourceVersion).To(Equal(claimedHardware.ResourceVersion),
		"Expected already-claimed Hardware not to be rewritten on subsequent reconciles")
}

func Test_Machine_reconciliation_quietly_requeues_hardware_claim_conflict(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	managementClient := kubernetesClientWithObjects(t, objects)
	tinkerbellClient := &hardwarePatchConflictClient{Client: managementClient}

	result, err := reconcileMachineWithClients(
		managementClient,
		tinkerbellClient,
		tinkerbellMachineName,
		clusterNamespace,
	)
	g.Expect(err).NotTo(HaveOccurred(), "Expected Hardware claim conflict to requeue without an error")
	g.Expect(result.RequeueAfter).To(BeNumerically(">", 0), "Expected an explicit delayed requeue")

	persisted := &tinkv2.Hardware{}
	g.Expect(managementClient.Get(
		context.Background(),
		types.NamespacedName{Name: hardwareName, Namespace: clusterNamespace},
		persisted,
	)).To(Succeed())
	g.Expect(persisted.Labels).NotTo(HaveKey(machine.HardwareOwnerNameLabel),
		"Expected failed claim not to persist an owner")
}

func Test_Machine_reconciliation_workflow_complete(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()

	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
		validTemplate(tinkerbellMachineName, clusterNamespace),
		validWorkflow(tinkerbellMachineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred(), "Unexpected reconciliation error")

	ctx := context.Background()

	namespacedName := types.NamespacedName{
		Name:      tinkerbellMachineName,
		Namespace: clusterNamespace,
	}

	updatedMachine := &infrastructurev1.TinkerbellMachine{}
	g.Expect(client.Get(ctx, namespacedName, updatedMachine)).To(Succeed())

	// From https://cluster-api.sigs.k8s.io/developer/providers/machine-infrastructure.html#normal-resource.
	t.Run("sets_provider_id_with_selected_hardware_id", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		g.Expect(updatedMachine.Spec.ProviderID).To(Equal(fmt.Sprintf("tinkerbell://%s/%s", clusterNamespace, hardwareName)),
			"Expected ProviderID field to include hardwareUUID")
	})

	// From https://cluster-api.sigs.k8s.io/developer/providers/machine-infrastructure.html#normal-resource.
	t.Run("sets_tinkerbell_machine_status_to_ready", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		g.Expect(updatedMachine.Status.Ready).To(BeTrue(), "Machine is not ready")
		g.Expect(updatedMachine.Status.Initialization).NotTo(BeNil(), "Expected initialization status to be set")
		g.Expect(updatedMachine.Status.Initialization.Provisioned).NotTo(BeNil(), "Expected initialization.provisioned to be set")
		g.Expect(*updatedMachine.Status.Initialization.Provisioned).To(BeTrue(), "Expected initialization.provisioned to be true")
	})

	// From https://cluster-api.sigs.k8s.io/developer/providers/machine-infrastructure.html#normal-resource.
	t.Run("sets_tinkerbell_finalizer", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		g.Expect(updatedMachine.ObjectMeta.Finalizers).NotTo(BeEmpty(), "Expected at least one finalizer to be set")
	})

	// From https://cluster-api.sigs.k8s.io/developer/providers/machine-infrastructure.html#normal-resource.
	t.Run("sets_tinkerbell_machine_IP_address", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		g.Expect(updatedMachine.Status.Addresses).NotTo(BeEmpty(), "Expected at least one IP address to be populated")

		g.Expect(updatedMachine.Status.Addresses[0].Address).To(BeEquivalentTo(hardwareIP),
			"Expected first IP address to be %q", hardwareIP)
	})

	// So it becomes unavailable for other clusters.
	t.Run("sets_ownership_label_on_selected_hardware", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		hardwareNamespacedName := types.NamespacedName{
			Name:      hardwareName,
			Namespace: clusterNamespace,
		}

		updatedHardware := &tinkv2.Hardware{}
		g.Expect(client.Get(ctx, hardwareNamespacedName, updatedHardware)).To(Succeed())

		g.Expect(updatedHardware.ObjectMeta.Labels).To(
			HaveKeyWithValue(machine.HardwareOwnerNameLabel, tinkerbellMachineName),
			"Expected owner name label to be set on Hardware")

		g.Expect(updatedHardware.ObjectMeta.Labels).To(
			HaveKeyWithValue(machine.HardwareOwnerNamespaceLabel, clusterNamespace),
			"Expected owner namespace label to be set on Hardware")
	})

	// Ensure idempotency of reconcile operation. E.g. we shouldn't try to create the template with the same name
	// on every iteration.
	t.Run("succeeds_when_executed_twice", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
		g.Expect(err).NotTo(HaveOccurred(), "Unexpected reconciliation error")
	})

	// Status should be updated on every run.
	//
	// Don't execute this test in parallel, as we reset status here.
	t.Run("refreshes_status_when_machine_is_already_provisioned", func(t *testing.T) { //nolint:paralleltest
		updatedMachine.Status.Addresses = nil
		g := NewWithT(t)

		g.Expect(client.Update(context.Background(), updatedMachine)).To(Succeed())
		_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
		g.Expect(err).NotTo(HaveOccurred())

		updatedMachine = &infrastructurev1.TinkerbellMachine{}
		g.Expect(client.Get(ctx, namespacedName, updatedMachine)).To(Succeed())
		g.Expect(updatedMachine.Status.Addresses).NotTo(BeEmpty(), "Machine status should be updated on every reconciliation")
	})
}

func Test_Machine_reconciliation(t *testing.T) {
	t.Parallel()

	t.Run("is_not_requeued_when", func(t *testing.T) {
		t.Parallel()

		// Requeue will be handled when resource is created.
		t.Run("is_requeued_when_machine_object_is_missing",
			machineReconciliationIsRequeuedWhenTinkerbellMachineObjectIsMissing)

		// From https://cluster-api.sigs.k8s.io/developer/providers/cluster-infrastructure.html#behavior
		// Requeue will be handled when ownerRef is set
		t.Run("machine_has_no_owner_set", machineReconciliationIsRequeuedWhenTinkerbellMachineHasNoOwnerSet)

		// From https://cluster-api.sigs.k8s.io/developer/providers/cluster-infrastructure.html#behavior
		// Requeue will be handled when bootstrap secret is set through the Watch on Machines
		t.Run("bootstrap_secret_is_not_ready", machineReconciliationIsRequeuedWhenBootstrapSecretIsNotReady)

		// From https://cluster-api.sigs.k8s.io/developer/providers/cluster-infrastructure.html#behavior
		// Requeue will be handled when bootstrap secret is set through the Watch on Clusters
		t.Run("cluster_infrastructure_is_not_ready", machineReconciliationIsRequeuedWhenClusterInfrastructureIsNotReady)

		// Upgrade edge case: pre-v0.7 clusters have Ready=true but no Initialization field.
		// The OR gate should treat this as ready for backward compatibility.
		t.Run("cluster_ready_but_initialization_nil", machineReconciliationProceedsWhenClusterReadyButInitializationNil)
	})

	t.Run("fails_when", func(t *testing.T) {
		t.Parallel()

		t.Run("reconciler_is_nil", machineReconciliationPanicsWhenReconcilerIsNil)
		t.Run("reconciler_has_no_client_set", machineReconciliationPanicsWhenReconcilerHasNoClientSet)

		// CAPI spec says this is optional, but @detiber says it's effectively required, so treat it as so.
		t.Run("machine_has_no_version_set", machineReconciliationFailsWhenMachineHasNoVersionSet)

		t.Run("associated_cluster_object_does_not_exist",
			machineReconciliationFailsWhenAssociatedClusterObjectDoesNotExist)

		t.Run("associated_tinkerbell_cluster_object_does_not_exist",
			machineReconciliationFailsWhenAssociatedTinkerbellClusterObjectDoesNotExist)

		// If for example CAPI changes key used to store bootstrap date, we shouldn't try to create machines
		// with empty bootstrap config, we should fail early instead.
		t.Run("bootstrap_config_is_empty", machineReconciliationFailsWhenBootstrapConfigIsEmpty)
		t.Run("bootstrap_config_has_no_value_key", machineReconciliationFailsWhenBootstrapConfigHasNoValueKey)

		t.Run("there_is_no_hardware_available", machineReconciliationFailsWhenThereIsNoHardwareAvailable)

		t.Run("selected_hardware_has_no_ip_address_set", machineReconciliationFailsWhenSelectedHardwareHasNoIPAddressSet)
	})

	// Single hardware should only ever be used for a single machine.
	t.Run("selects_unique_and_available_hardware_for_each_machine",
		machineReconciliationSelectsUniqueAndAvailablehardwareForEachMachine)

	t.Run("selects_unique_and_available_hardware_for_each_machine_filtering_by_required_hardware_affinity", //nolint:paralleltest
		machineReconciliationSelectsUniqueAndAvailablehardwareForEachMachineFilteringByRequiredHardwareAffinity)

	t.Run("selects_unique_and_available_hardware_for_each_machine_filtering_by_preferred_hardware_affinity", //nolint:paralleltest
		machineReconciliationSelectsUniqueAndAvailablehardwareForEachMachineFilteringByPreferredHardwareAffinity)

	t.Run("selects_unique_and_available_hardware_for_each_machine_filtering_by_required_and_preferred_hardware_affinity", //nolint:paralleltest
		machineReconciliationSelectsUniqueAndAvailablehardwareForEachMachineFilteringByRequiredAndPreferredHardwareAffinity)

	// Patching Hardware and TinkerbellMachine are not atomic operations, so we should handle situation, when
	// misspelling process is aborted in the middle.
	//
	// Without that, new Hardware will be selected each time.
	t.Run("uses_already_selected_hardware_if_patching_tinkerbell_machine_failed",
		machineReconciliationUsesAlreadySelectedHardwareIfPatchingTinkerbellMachineFailed)

	t.Run("when_machine_is_scheduled_for_removal_it", func(t *testing.T) {
		t.Parallel()

		// From https://cluster-api.sigs.k8s.io/developer/providers/machine-infrastructure.html#behavior
		t.Run("removes_tinkerbell_finalizer", notImplemented)

		// Removing machine should release used hardware.
		t.Run("marks_hardware_as_available_for_other_machines", notImplemented)
	})
}

func Test_Machine_reconciliation_when_machine_is_scheduled_for_removal_it(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, ""),
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, uuid.New().String(), hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	ctx := context.Background()

	tinkerbellMachineNamespacedName := types.NamespacedName{
		Name:      tinkerbellMachineName,
		Namespace: clusterNamespace,
	}

	updatedMachine := &infrastructurev1.TinkerbellMachine{}
	g.Expect(client.Get(ctx, tinkerbellMachineNamespacedName, updatedMachine)).To(Succeed())

	claimedHardware := &tinkv2.Hardware{}
	g.Expect(client.Get(ctx, types.NamespacedName{Name: hardwareName, Namespace: clusterNamespace}, claimedHardware)).To(Succeed())
	g.Expect(claimedHardware.Spec.Instance.UserData).NotTo(BeNil(),
		"claiming the hardware should have written user data; without it the release assertions below are vacuous")

	g.Expect(client.Delete(ctx, updatedMachine)).To(Succeed())
	_, err = reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	hardwareNamespacedName := types.NamespacedName{
		Name:      hardwareName,
		Namespace: clusterNamespace,
	}

	updatedHardware := &tinkv2.Hardware{}
	g.Expect(client.Get(ctx, hardwareNamespacedName, updatedHardware)).To(Succeed())

	t.Run("removes_tinkerbell_machine_finalizer_from_hardware", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		g.Expect(updatedHardware.ObjectMeta.GetFinalizers()).To(BeEmpty())
	})

	t.Run("makes_hardware_available_for_other_machines", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		g.Expect(updatedHardware.ObjectMeta.Labels).NotTo(HaveKey(machine.HardwareOwnerNameLabel),
			"Found hardware owner name label")
		g.Expect(updatedHardware.ObjectMeta.Labels).NotTo(HaveKey(machine.HardwareOwnerNamespaceLabel),
			"Found hardware owner namespace label")
	})

	t.Run("clears_user_data_from_hardware", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		g.Expect(updatedHardware.Spec.Instance.UserData).To(BeNil(),
			"released hardware must not keep the machine configuration; Tootles would serve it to the next netboot")
	})
}

func machineReconciliationPanicsWhenReconcilerIsNil(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	var machineController *machine.TinkerbellMachineReconciler

	request := ctrl.Request{
		NamespacedName: types.NamespacedName{
			Namespace: clusterNamespace,
			Name:      tinkerbellMachineName,
		},
	}

	defer func() {
		if recover() == nil {
			t.Fatal("expected panic but received none")
		}
	}()

	_, err := machineController.Reconcile(context.TODO(), request)
	g.Expect(err).To(MatchError(machine.ErrConfigurationNil))
}

func machineReconciliationPanicsWhenReconcilerHasNoClientSet(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	machineController := &machine.TinkerbellMachineReconciler{}

	request := ctrl.Request{
		NamespacedName: types.NamespacedName{
			Namespace: clusterNamespace,
			Name:      tinkerbellMachineName,
		},
	}

	defer func() {
		if recover() == nil {
			t.Fatal("expected panic but received none")
		}
	}()

	_, err := machineController.Reconcile(context.TODO(), request)
	g.Expect(err).To(MatchError(machine.ErrMissingClient))
}

//nolint:unparam
func reconcileMachineWithClient(client client.Client, name, namespace string) (ctrl.Result, error) {
	return reconcileMachineWithClients(client, client, name, namespace)
}

func reconcileMachineWithClients(
	managementClient client.Client,
	tinkerbellClient client.Client,
	name,
	namespace string,
) (ctrl.Result, error) {
	scheme := runtime.NewScheme()
	_ = controller.AddToSchemeTinkerbell(scheme)
	_ = infrastructurev1.AddToScheme(scheme)
	_ = clusterv1.AddToScheme(scheme)
	_ = ipamv1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	machineController := &machine.TinkerbellMachineReconciler{
		Client:           managementClient,
		TinkerbellClient: tinkerbellClient,
		Scheme:           scheme,
	}

	request := ctrl.Request{
		NamespacedName: types.NamespacedName{
			Name:      name,
			Namespace: namespace,
		},
	}

	r, err := machineController.Reconcile(context.TODO(), request)
	if err != nil {
		return r, fmt.Errorf("error with Reconcile: %w", err)
	}

	return r, nil
}

func machineReconciliationIsRequeuedWhenTinkerbellMachineObjectIsMissing(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	result, err := reconcileMachineWithClient(kubernetesClientWithObjects(t, nil), tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred(), "Reconciling when machine object does not exist should not return error")
	g.Expect(result.IsZero()).To(BeTrue(), "Expected no requeue to be requested")
}

func machineReconciliationIsRequeuedWhenTinkerbellMachineHasNoOwnerSet(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	hardwareUUID := uuid.New().String()
	tinkerbellMachine := validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID)
	tinkerbellMachine.OwnerReferences = nil

	objects := []runtime.Object{
		tinkerbellMachine,
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	result, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred(), "Reconciling when machine object does not exist should not return error")
	g.Expect(result.IsZero()).To(BeTrue(), "Expected no requeue to be requested")
}

func machineReconciliationIsRequeuedWhenBootstrapSecretIsNotReady(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	machineWithoutSecretReference := validMachine(machineName, clusterNamespace, clusterName)
	machineWithoutSecretReference.Spec.Bootstrap.DataSecretName = nil

	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		machineWithoutSecretReference,
		validSecret(machineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	result, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(result.IsZero()).To(BeTrue(), "Expected no requeue to be requested")
}

func machineReconciliationIsRequeuedWhenClusterInfrastructureIsNotReady(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	notReadyTinkerbellCluster := validTinkerbellCluster(clusterName, clusterNamespace)
	notReadyTinkerbellCluster.Status.Ready = false
	notReadyTinkerbellCluster.Status.Initialization = nil

	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		notReadyTinkerbellCluster,
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	result, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(result.IsZero()).To(BeTrue(), "Expected no requeue to be requested")
}

// machineReconciliationProceedsWhenClusterReadyButInitializationNil verifies that
// the machine reconciler treats a TinkerbellCluster with Ready=true but
// Initialization=nil as ready. This simulates a pre-v0.7 cluster upgraded
// in-place that only has status.ready set (the v1beta1 contract field).
func machineReconciliationProceedsWhenClusterReadyButInitializationNil(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	upgradedCluster := validTinkerbellCluster(clusterName, clusterNamespace)
	upgradedCluster.Status.Ready = true
	upgradedCluster.Status.Initialization = nil // simulates pre-v0.7 cluster

	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		upgradedCluster,
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	k8sClient := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(k8sClient, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	// Verify reconciliation proceeded past the cluster readiness gate by
	// checking that the TinkerbellMachine received its finalizer, which is
	// only added inside scope.Reconcile() (after the gate).
	updatedMachine := &infrastructurev1.TinkerbellMachine{}
	g.Expect(k8sClient.Get(context.TODO(), types.NamespacedName{
		Name:      tinkerbellMachineName,
		Namespace: clusterNamespace,
	}, updatedMachine)).To(Succeed())
	g.Expect(updatedMachine.Finalizers).To(ContainElement(infrastructurev1.MachineFinalizer),
		"Expected finalizer to be set, indicating reconciliation proceeded past the cluster readiness gate")
}

func machineReconciliationFailsWhenMachineHasNoVersionSet(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	machineWithoutVersion := validMachine(machineName, clusterNamespace, clusterName)
	machineWithoutVersion.Spec.Version = ""

	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		machineWithoutVersion,
		validSecret(machineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).To(MatchError(machine.ErrMachineVersionEmpty))
}

func machineReconciliationFailsWhenBootstrapConfigIsEmpty(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	emptySecret := validSecret(machineName, clusterNamespace)
	emptySecret.Data["value"] = nil

	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		emptySecret,
	}

	_, err := reconcileMachineWithClient(kubernetesClientWithObjects(t, objects), tinkerbellMachineName, clusterNamespace)
	g.Expect(err).To(MatchError(machine.ErrBootstrapUserDataEmpty))
}

func machineReconciliationFailsWhenBootstrapConfigHasNoValueKey(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	emptySecret := validSecret(machineName, clusterNamespace)
	emptySecret.Data = nil

	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		emptySecret,
	}

	_, err := reconcileMachineWithClient(kubernetesClientWithObjects(t, objects), tinkerbellMachineName, clusterNamespace)
	g.Expect(err).To(MatchError(machine.ErrMissingBootstrapDataSecretValueKey))
}

func machineReconciliationFailsWhenAssociatedClusterObjectDoesNotExist(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		// validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	_, err := reconcileMachineWithClient(kubernetesClientWithObjects(t, objects), tinkerbellMachineName, clusterNamespace)
	g.Expect(err).To(SatisfyAll(
		MatchError(ContainSubstring("not found")),
		MatchError(ContainSubstring("getting cluster from metadata")),
	))
}

func machineReconciliationFailsWhenAssociatedTinkerbellClusterObjectDoesNotExist(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		// validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	_, err := reconcileMachineWithClient(kubernetesClientWithObjects(t, objects), tinkerbellMachineName, clusterNamespace)
	g.Expect(err).To(MatchError(ContainSubstring("getting TinkerbellCluster object")))
}

func machineReconciliationFailsWhenThereIsNoHardwareAvailable(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		// validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	_, err := reconcileMachineWithClient(kubernetesClientWithObjects(t, objects), tinkerbellMachineName, clusterNamespace)
	g.Expect(err).To(MatchError(machine.ErrNoHardwareAvailable))
}

func machineReconciliationFailsWhenSelectedHardwareHasNoIPAddressSet(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	malformedHardware := validHardware(hardwareName, hardwareUUID, "")
	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		malformedHardware,
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	_, err := reconcileMachineWithClient(kubernetesClientWithObjects(t, objects), tinkerbellMachineName, clusterNamespace)
	g.Expect(err).To(MatchError(machine.ErrHardwareFirstInterfaceDHCPMissingIP))
}

func machineReconciliationSelectsUniqueAndAvailablehardwareForEachMachine(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	secondMachineName := "secondMachineName"
	secondHardwareName := "secondHardwareName"

	firstHardwareUUID := uuid.New().String()
	secondHardwareUUID := uuid.New().String()

	secondTinkerbellMachineName := "secondTinkerbellMachineName"

	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, firstHardwareUUID),
		validTinkerbellMachine(secondTinkerbellMachineName, clusterNamespace, secondMachineName, secondHardwareUUID),

		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),

		validHardware(hardwareName, firstHardwareUUID, hardwareIP),
		validHardware(secondHardwareName, secondHardwareUUID, "2.2.2.2"),

		validMachine(machineName, clusterNamespace, clusterName),
		validMachine(secondMachineName, clusterNamespace, clusterName),

		validSecret(machineName, clusterNamespace),
		validSecret(secondMachineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	tinkerbellMachineNamespacedName := types.NamespacedName{
		Name:      tinkerbellMachineName,
		Namespace: clusterNamespace,
	}

	ctx := context.Background()

	firstMachine := &infrastructurev1.TinkerbellMachine{}
	g.Expect(client.Get(ctx, tinkerbellMachineNamespacedName, firstMachine)).To(Succeed(), "Getting first updated machine")

	_, err = reconcileMachineWithClient(client, secondTinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	tinkerbellMachineNamespacedName.Name = secondTinkerbellMachineName

	secondMachine := &infrastructurev1.TinkerbellMachine{}
	g.Expect(client.Get(ctx, tinkerbellMachineNamespacedName, secondMachine)).To(Succeed())

	g.Expect(firstMachine.Spec.HardwareName).NotTo(BeEquivalentTo(secondMachine.Spec.HardwareName),
		"Two machines use the same hardware")
}

func machineReconciliationUsesAlreadySelectedHardwareIfPatchingTinkerbellMachineFailed(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	expectedHardwareName := "alreadyOwnedHardware"
	alreadyOwnedHardware := validHardware(expectedHardwareName, uuid.New().String(), "2.2.2.2")
	alreadyOwnedHardware.Labels = map[string]string{
		machine.HardwareOwnerNameLabel:      tinkerbellMachineName,
		machine.HardwareOwnerNamespaceLabel: clusterNamespace,
	}

	hardwareUUID := uuid.New().String()

	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		alreadyOwnedHardware,
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	ctx := context.Background()

	tinkerbellMachineNamespacedName := types.NamespacedName{
		Name:      tinkerbellMachineName,
		Namespace: clusterNamespace,
	}

	updatedMachine := &infrastructurev1.TinkerbellMachine{}
	g.Expect(client.Get(ctx, tinkerbellMachineNamespacedName, updatedMachine)).To(Succeed())

	g.Expect(updatedMachine.Spec.HardwareName).To(BeEquivalentTo(expectedHardwareName),
		"Wrong hardware selected. Expected %q", expectedHardwareName)
}

func machineReconciliationSelectsUniqueAndAvailablehardwareForEachMachineFilteringByRequiredHardwareAffinity(t *testing.T) {
	machineReconciliationHardwareAffinityHelper(t, testOptions{
		HardwareAffinity: &infrastructurev1.HardwareAffinity{
			Required: []infrastructurev1.HardwareAffinityTerm{
				{
					LabelSelector: metav1.LabelSelector{
						MatchExpressions: []metav1.LabelSelectorRequirement{
							{
								Key:      "rack",
								Operator: metav1.LabelSelectorOpIn,
								Values:   []string{"foo"},
							},
						},
					},
				},
			},
		},
	}, testOptions{
		HardwareAffinity: &infrastructurev1.HardwareAffinity{
			Required: []infrastructurev1.HardwareAffinityTerm{
				{
					LabelSelector: metav1.LabelSelector{
						MatchExpressions: []metav1.LabelSelectorRequirement{
							{
								Key:      "rack",
								Operator: metav1.LabelSelectorOpNotIn,
								Values:   []string{"foo", "baz"},
							},
						},
					},
				},
			},
		},
	},
		testOptions{
			HardwareAffinity: &infrastructurev1.HardwareAffinity{
				Required: []infrastructurev1.HardwareAffinityTerm{
					// required terms are OR'd, so this one shouldn't affect the results
					{
						LabelSelector: metav1.LabelSelector{
							MatchLabels: map[string]string{"rack": "non-existent"},
						},
					},
					{
						LabelSelector: metav1.LabelSelector{
							MatchLabels: map[string]string{"rack": "baz"},
						},
					},
				},
			},
		})
}

func machineReconciliationSelectsUniqueAndAvailablehardwareForEachMachineFilteringByPreferredHardwareAffinity(t *testing.T) {
	machineReconciliationHardwareAffinityHelper(t, testOptions{
		HardwareAffinity: &infrastructurev1.HardwareAffinity{
			Preferred: []infrastructurev1.WeightedHardwareAffinityTerm{
				{
					Weight: 12,
					HardwareAffinityTerm: infrastructurev1.HardwareAffinityTerm{
						LabelSelector: metav1.LabelSelector{
							MatchLabels: map[string]string{"rack": "foo"},
						},
					},
				},
				{
					Weight: 10,
					HardwareAffinityTerm: infrastructurev1.HardwareAffinityTerm{
						LabelSelector: metav1.LabelSelector{
							MatchLabels: map[string]string{"rack": "bar"},
						},
					},
				},
				{
					Weight: 11,
					HardwareAffinityTerm: infrastructurev1.HardwareAffinityTerm{
						LabelSelector: metav1.LabelSelector{
							MatchLabels: map[string]string{"rack": "baz"},
						},
					},
				},
			},
		},
	},
		testOptions{
			HardwareAffinity: &infrastructurev1.HardwareAffinity{
				Preferred: []infrastructurev1.WeightedHardwareAffinityTerm{
					{
						Weight: 50,
						HardwareAffinityTerm: infrastructurev1.HardwareAffinityTerm{
							LabelSelector: metav1.LabelSelector{
								MatchLabels: map[string]string{"rack": "bar"},
							},
						},
					},
					{
						Weight: 49,
						HardwareAffinityTerm: infrastructurev1.HardwareAffinityTerm{
							LabelSelector: metav1.LabelSelector{
								MatchLabels: map[string]string{"rack": "baz"},
							},
						},
					},
					{
						Weight: 49,
						HardwareAffinityTerm: infrastructurev1.HardwareAffinityTerm{
							LabelSelector: metav1.LabelSelector{
								MatchExpressions: []metav1.LabelSelectorRequirement{
									{
										Key:      "rack",
										Operator: metav1.LabelSelectorOpIn,
										Values:   []string{"foo"},
									},
								},
							},
						},
					},
				},
			},
		}, testOptions{
			HardwareAffinity: &infrastructurev1.HardwareAffinity{
				Preferred: []infrastructurev1.WeightedHardwareAffinityTerm{
					{
						Weight: 91,
						HardwareAffinityTerm: infrastructurev1.HardwareAffinityTerm{
							LabelSelector: metav1.LabelSelector{
								MatchExpressions: []metav1.LabelSelectorRequirement{
									{
										Key:      "rack",
										Operator: metav1.LabelSelectorOpNotIn,
										Values:   []string{"bar", "foo"},
									},
								},
							},
						},
					},
					{
						Weight: 90,
						HardwareAffinityTerm: infrastructurev1.HardwareAffinityTerm{
							LabelSelector: metav1.LabelSelector{
								MatchExpressions: []metav1.LabelSelectorRequirement{
									{
										Key:      "rack",
										Operator: metav1.LabelSelectorOpIn,
										Values:   []string{"foo"},
									},
								},
							},
						},
					},
				},
			},
		})
}

func machineReconciliationSelectsUniqueAndAvailablehardwareForEachMachineFilteringByRequiredAndPreferredHardwareAffinity(t *testing.T) {
	machineReconciliationHardwareAffinityHelper(t,
		testOptions{
			HardwareAffinity: &infrastructurev1.HardwareAffinity{
				// least preferred per preferences, but required so we must pick it
				Required: []infrastructurev1.HardwareAffinityTerm{
					{
						LabelSelector: metav1.LabelSelector{
							MatchLabels: map[string]string{"rack": "foo"},
						},
					},
				},
				Preferred: []infrastructurev1.WeightedHardwareAffinityTerm{
					{
						Weight: 50,
						HardwareAffinityTerm: infrastructurev1.HardwareAffinityTerm{
							LabelSelector: metav1.LabelSelector{
								MatchLabels: map[string]string{"rack": "bar"},
							},
						},
					},
					{
						Weight: 50,
						HardwareAffinityTerm: infrastructurev1.HardwareAffinityTerm{
							LabelSelector: metav1.LabelSelector{
								MatchLabels: map[string]string{"rack": "baz"},
							},
						},
					},
					{
						Weight: 0,
						HardwareAffinityTerm: infrastructurev1.HardwareAffinityTerm{
							LabelSelector: metav1.LabelSelector{
								MatchExpressions: []metav1.LabelSelectorRequirement{
									{
										Key:      "rack",
										Operator: metav1.LabelSelectorOpIn,
										Values:   []string{"foo"},
									},
								},
							},
						},
					},
				},
			},
		}, testOptions{
			HardwareAffinity: &infrastructurev1.HardwareAffinity{
				// these are OR'd so it should select everything, but we select for 'bar' via preferences
				Required: []infrastructurev1.HardwareAffinityTerm{
					{
						LabelSelector: metav1.LabelSelector{
							MatchLabels: map[string]string{"rack": "non-existent"},
						},
					},
					{
						LabelSelector: metav1.LabelSelector{
							MatchLabels: map[string]string{"rack": "something-else"},
						},
					},
					{
						LabelSelector: metav1.LabelSelector{
							MatchLabels: map[string]string{"rack": "foo"},
						},
					},
					{
						LabelSelector: metav1.LabelSelector{
							MatchLabels: map[string]string{"rack": "bar"},
						},
					},
					{
						LabelSelector: metav1.LabelSelector{
							MatchLabels: map[string]string{"rack": "baz"},
						},
					},
				},
				Preferred: []infrastructurev1.WeightedHardwareAffinityTerm{
					{
						Weight: 91,
						HardwareAffinityTerm: infrastructurev1.HardwareAffinityTerm{
							LabelSelector: metav1.LabelSelector{
								MatchExpressions: []metav1.LabelSelectorRequirement{
									{
										Key:      "rack",
										Operator: metav1.LabelSelectorOpNotIn,
										Values:   []string{"foo", "baz"},
									},
								},
							},
						},
					},
					{
						Weight: 90,
						HardwareAffinityTerm: infrastructurev1.HardwareAffinityTerm{
							LabelSelector: metav1.LabelSelector{
								MatchExpressions: []metav1.LabelSelectorRequirement{
									{
										Key:      "rack",
										Operator: metav1.LabelSelectorOpIn,
										Values:   []string{"foo"},
									},
								},
							},
						},
					},
				},
			},
		},
		testOptions{
			HardwareAffinity: &infrastructurev1.HardwareAffinity{
				Required: []infrastructurev1.HardwareAffinityTerm{
					{
						LabelSelector: metav1.LabelSelector{
							MatchExpressions: []metav1.LabelSelectorRequirement{
								{
									Key:      "non-existent-key",
									Operator: metav1.LabelSelectorOpDoesNotExist,
								},
							},
						},
					},
				},
				Preferred: []infrastructurev1.WeightedHardwareAffinityTerm{
					{
						Weight: 50,
						HardwareAffinityTerm: infrastructurev1.HardwareAffinityTerm{
							LabelSelector: metav1.LabelSelector{
								MatchLabels: map[string]string{"rack": "baz"},
							},
						},
					},
					{
						Weight: 10,
						HardwareAffinityTerm: infrastructurev1.HardwareAffinityTerm{
							LabelSelector: metav1.LabelSelector{
								MatchLabels: map[string]string{"rack": "foo"},
							},
						},
					},
				},
			},
		})
}

func machineReconciliationHardwareAffinityHelper(t *testing.T, fooOptions testOptions, barOptions testOptions, bazOptions testOptions) {
	t.Helper()
	t.Parallel()
	g := NewWithT(t)

	fooMachineName := "fooMachineName"
	barMachineName := "barMachineName"
	bazMachineName := "bazMachineName"

	firstHardwareUUID := uuid.New().String()
	secondHardwareUUID := uuid.New().String()
	thirdHardwareUUID := uuid.New().String()

	fooTinkerbellMachineName := "machineInRackFoo"
	barTinkerbellMachineName := "machineInRackBar"
	bazTinkerbellMachineName := "machineInRackBaz"
	fooHardwareName := "hwInRackFoo"
	barHardwareName := "hwInRackBar"
	bazHardwareName := "hwInRackBaz"
	objects := []runtime.Object{
		validTinkerbellMachine(bazTinkerbellMachineName, clusterNamespace, bazMachineName, thirdHardwareUUID, bazOptions),
		validTinkerbellMachine(fooTinkerbellMachineName, clusterNamespace, fooMachineName, firstHardwareUUID, fooOptions),
		validTinkerbellMachine(barTinkerbellMachineName, clusterNamespace, barMachineName, secondHardwareUUID, barOptions),

		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),

		validHardware(bazHardwareName, thirdHardwareUUID, "3.3.3.3", testOptions{Labels: map[string]string{"rack": "baz"}}),
		validHardware(barHardwareName, secondHardwareUUID, "2.2.2.2", testOptions{Labels: map[string]string{"rack": "bar"}}),
		validHardware(fooHardwareName, firstHardwareUUID, "1.1.1.1", testOptions{Labels: map[string]string{"rack": "foo"}}),

		validMachine(barMachineName, clusterNamespace, clusterName),
		validMachine(fooMachineName, clusterNamespace, clusterName),
		validMachine(bazMachineName, clusterNamespace, clusterName),

		validSecret(fooMachineName, clusterNamespace),
		validSecret(barMachineName, clusterNamespace),
		validSecret(bazMachineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(client, fooTinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	tinkerbellMachineNamespacedName := types.NamespacedName{
		Name:      fooTinkerbellMachineName,
		Namespace: clusterNamespace,
	}

	ctx := context.Background()

	fooMachine := &infrastructurev1.TinkerbellMachine{}
	g.Expect(client.Get(ctx, tinkerbellMachineNamespacedName, fooMachine)).To(Succeed(), "Getting first updated machine")

	_, err = reconcileMachineWithClient(client, barTinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	tinkerbellMachineNamespacedName.Name = barTinkerbellMachineName
	barMachine := &infrastructurev1.TinkerbellMachine{}
	g.Expect(client.Get(ctx, tinkerbellMachineNamespacedName, barMachine)).To(Succeed())

	_, err = reconcileMachineWithClient(client, bazTinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	tinkerbellMachineNamespacedName.Name = bazTinkerbellMachineName
	bazMachine := &infrastructurev1.TinkerbellMachine{}
	g.Expect(client.Get(ctx, tinkerbellMachineNamespacedName, bazMachine)).To(Succeed())

	g.Expect(fooMachine.Spec.HardwareName).To(Equal(fooHardwareName))
	g.Expect(barMachine.Spec.HardwareName).To(Equal(barHardwareName))
	g.Expect(bazMachine.Spec.HardwareName).To(Equal(bazHardwareName))
}

func Test_Machine_reconciliation_uses_cluster_level_template_inline(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()

	clusterTemplateData := `version: "0.1"
name: cluster_override
global_timeout: 6000
tasks:
  - name: "cluster-task"
    worker: "{{.device_1}}"
    actions:
      - name: "cluster-action"
        image: cluster-image
        timeout: 90`

	tinkCluster := validTinkerbellCluster(clusterName, clusterNamespace)
	tinkCluster.Spec.TemplateInline = clusterTemplateData

	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		tinkCluster,
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred(), "Unexpected reconciliation error")

	// The machine runs the Tasks the cluster-level template converts to.
	expectNativeWorkflow(g, client, clusterTemplateData)
}

func Test_Machine_reconciliation_uses_cluster_level_template_ref(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()

	refTemplateData := `version: "0.1"
name: ref_override
global_timeout: 6000
tasks:
  - name: "ref-task"
    worker: "{{.device_1}}"
    actions:
      - name: "ref-action"
        image: ref-image
        timeout: 90`
	refTemplate := &tinkv1.Template{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "my-shared-template",
			Namespace: clusterNamespace,
		},
		Spec: tinkv1.TemplateSpec{
			Data: &refTemplateData,
		},
	}

	tinkCluster := validTinkerbellCluster(clusterName, clusterNamespace)
	tinkCluster.Spec.TemplateInline = "" // Clear so TemplateRef takes effect.
	tinkCluster.Spec.TemplateRef = &infrastructurev1.ObjectRef{
		Name:      "my-shared-template",
		Namespace: clusterNamespace,
	}

	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		tinkCluster,
		refTemplate,
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred(), "Unexpected reconciliation error")

	// The machine runs the Tasks the referenced template converts to.
	expectNativeWorkflow(g, client, refTemplateData)
}

func Test_Machine_reconciliation_uses_machine_level_template_inline(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()

	machineTemplateData := `version: "0.1"
name: machine_inline
global_timeout: 6000
tasks:
  - name: "machine-task"
    worker: "{{.device_1}}"
    actions:
      - name: "machine-action"
        image: machine-image
        timeout: 90`

	tinkMachine := validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID)
	tinkMachine.Spec.TemplateInline = machineTemplateData

	// Cluster also has a template — machine-level should take precedence.
	tinkCluster := validTinkerbellCluster(clusterName, clusterNamespace)

	objects := []runtime.Object{
		tinkMachine,
		validCluster(clusterName, clusterNamespace),
		tinkCluster,
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred(), "Unexpected reconciliation error")

	// The machine runs the Tasks the machine-level template converts to, not the cluster-level one.
	expectNativeWorkflow(g, client, machineTemplateData)
}

func Test_Machine_reconciliation_uses_machine_level_template_ref(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()

	refTemplateData := `version: "0.1"
name: machine_ref
global_timeout: 6000
tasks:
  - name: "machine-ref-task"
    worker: "{{.device_1}}"
    actions:
      - name: "machine-ref-action"
        image: machine-ref-image
        timeout: 90`
	refTemplate := &tinkv1.Template{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "my-machine-template",
			Namespace: clusterNamespace,
		},
		Spec: tinkv1.TemplateSpec{
			Data: &refTemplateData,
		},
	}

	tinkMachine := validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID)
	tinkMachine.Spec.TemplateRef = &infrastructurev1.ObjectRef{
		Name:      "my-machine-template",
		Namespace: clusterNamespace,
	}

	tinkCluster := validTinkerbellCluster(clusterName, clusterNamespace)
	tinkCluster.Spec.TemplateInline = "" // Clear so machine-level ref is the only source.

	objects := []runtime.Object{
		tinkMachine,
		validCluster(clusterName, clusterNamespace),
		tinkCluster,
		refTemplate,
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred(), "Unexpected reconciliation error")

	// The machine runs the Tasks the machine-level referenced template converts to.
	expectNativeWorkflow(g, client, refTemplateData)
}

func Test_Machine_reconciliation_fails_when_no_template_configured(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()

	tinkCluster := validTinkerbellCluster(clusterName, clusterNamespace)
	tinkCluster.Spec.TemplateInline = "" // No template at any level.

	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
		validCluster(clusterName, clusterNamespace),
		tinkCluster,
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).To(HaveOccurred(), "Expected reconciliation to fail when no template is configured")
	g.Expect(err.Error()).To(ContainSubstring("no tasks or template found"))

	// Verify no Template resource was created.
	ctx := context.Background()
	template := &tinkv1.Template{}
	lookupErr := client.Get(ctx, types.NamespacedName{
		Name:      tinkerbellMachineName,
		Namespace: clusterNamespace,
	}, template)
	g.Expect(lookupErr).To(HaveOccurred(), "Expected no Template to be created")
}

func Test_Machine_reconciliation_fails_when_template_ref_has_no_data(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()

	// Template exists but has nil spec.data.
	refTemplate := &tinkv1.Template{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "empty-template",
			Namespace: clusterNamespace,
		},
		Spec: tinkv1.TemplateSpec{
			Data: nil,
		},
	}

	tinkMachine := validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID)
	tinkMachine.Spec.TemplateRef = &infrastructurev1.ObjectRef{
		Name:      "empty-template",
		Namespace: clusterNamespace,
	}

	tinkCluster := validTinkerbellCluster(clusterName, clusterNamespace)
	tinkCluster.Spec.TemplateInline = "" // Clear cluster-level template.

	objects := []runtime.Object{
		tinkMachine,
		validCluster(clusterName, clusterNamespace),
		tinkCluster,
		refTemplate,
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).To(HaveOccurred(), "Expected reconciliation to fail when template ref has no data")
	g.Expect(err.Error()).To(ContainSubstring("has no spec.data"))
}

func Test_Machine_reconciliation_pausing(t *testing.T) {
	t.Parallel()

	t.Run("sets_paused_condition_when_machine_has_paused_annotation", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		hardwareUUID := uuid.New().String()

		pausedMachine := validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID)
		pausedMachine.Annotations = map[string]string{
			clusterv1.PausedAnnotation: "true",
		}

		objects := []runtime.Object{
			pausedMachine,
			validCluster(clusterName, clusterNamespace),
			validTinkerbellCluster(clusterName, clusterNamespace),
			validHardware(hardwareName, hardwareUUID, hardwareIP),
			validMachine(machineName, clusterNamespace, clusterName),
			validSecret(machineName, clusterNamespace),
		}

		k8sClient := kubernetesClientWithObjects(t, objects)

		result, err := reconcileMachineWithClient(k8sClient, tinkerbellMachineName, clusterNamespace)
		g.Expect(err).NotTo(HaveOccurred(), "Reconciling should not fail when machine is paused")
		g.Expect(result.IsZero()).To(BeTrue(), "Expected no requeue when paused")

		updatedMachine := &infrastructurev1.TinkerbellMachine{}
		g.Expect(k8sClient.Get(context.Background(), types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}, updatedMachine)).To(Succeed())

		pausedCondition := findCondition(updatedMachine.GetConditions(), clusterv1.PausedCondition)
		g.Expect(pausedCondition).NotTo(BeNil(), "Expected Paused condition to be set")
		g.Expect(pausedCondition.Status).To(Equal(metav1.ConditionTrue), "Expected Paused condition to be True")
		g.Expect(pausedCondition.Reason).To(Equal(clusterv1.PausedReason), "Expected Paused reason")
	})

	t.Run("sets_paused_condition_when_machine_has_paused_annotation_without_owner", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		// TinkerbellMachine with paused annotation but no OwnerRef (Machine not yet assigned).
		pausedMachine := &infrastructurev1.TinkerbellMachine{
			ObjectMeta: metav1.ObjectMeta{
				Name:      tinkerbellMachineName,
				Namespace: clusterNamespace,
				Annotations: map[string]string{
					clusterv1.PausedAnnotation: "true",
				},
			},
		}

		objects := []runtime.Object{
			pausedMachine,
		}

		k8sClient := kubernetesClientWithObjects(t, objects)

		result, err := reconcileMachineWithClient(k8sClient, tinkerbellMachineName, clusterNamespace)
		g.Expect(err).NotTo(HaveOccurred(), "Reconciling should not fail when machine is paused without owner")
		g.Expect(result.IsZero()).To(BeTrue(), "Expected no requeue when paused")

		updatedMachine := &infrastructurev1.TinkerbellMachine{}
		g.Expect(k8sClient.Get(context.Background(), types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}, updatedMachine)).To(Succeed())

		pausedCondition := findCondition(updatedMachine.GetConditions(), clusterv1.PausedCondition)
		g.Expect(pausedCondition).NotTo(BeNil(), "Expected Paused condition to be set even without owner Machine")
		g.Expect(pausedCondition.Status).To(Equal(metav1.ConditionTrue), "Expected Paused condition to be True")
		g.Expect(pausedCondition.Reason).To(Equal(clusterv1.PausedReason), "Expected Paused reason")
	})

	t.Run("sets_paused_condition_when_cluster_is_paused", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		hardwareUUID := uuid.New().String()

		pausedCluster := validCluster(clusterName, clusterNamespace)
		pausedCluster.Spec.Paused = new(true)

		objects := []runtime.Object{
			validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
			pausedCluster,
			validTinkerbellCluster(clusterName, clusterNamespace),
			validHardware(hardwareName, hardwareUUID, hardwareIP),
			validMachine(machineName, clusterNamespace, clusterName),
			validSecret(machineName, clusterNamespace),
		}

		k8sClient := kubernetesClientWithObjects(t, objects)

		result, err := reconcileMachineWithClient(k8sClient, tinkerbellMachineName, clusterNamespace)
		g.Expect(err).NotTo(HaveOccurred(), "Reconciling should not fail when cluster is paused")
		g.Expect(result.IsZero()).To(BeTrue(), "Expected no requeue when paused")

		updatedMachine := &infrastructurev1.TinkerbellMachine{}
		g.Expect(k8sClient.Get(context.Background(), types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}, updatedMachine)).To(Succeed())

		pausedCondition := findCondition(updatedMachine.GetConditions(), clusterv1.PausedCondition)
		g.Expect(pausedCondition).NotTo(BeNil(), "Expected Paused condition to be set")
		g.Expect(pausedCondition.Status).To(Equal(metav1.ConditionTrue), "Expected Paused condition to be True")
		g.Expect(pausedCondition.Reason).To(Equal(clusterv1.PausedReason), "Expected Paused reason")
	})

	t.Run("sets_not_paused_condition_when_not_paused", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		hardwareUUID := uuid.New().String()

		objects := []runtime.Object{
			validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
			validCluster(clusterName, clusterNamespace),
			validTinkerbellCluster(clusterName, clusterNamespace),
			validHardware(hardwareName, hardwareUUID, hardwareIP),
			validMachine(machineName, clusterNamespace, clusterName),
			validSecret(machineName, clusterNamespace),
		}

		k8sClient := kubernetesClientWithObjects(t, objects)

		_, err := reconcileMachineWithClient(k8sClient, tinkerbellMachineName, clusterNamespace)
		g.Expect(err).NotTo(HaveOccurred(), "Reconciling should not fail")

		updatedMachine := &infrastructurev1.TinkerbellMachine{}
		g.Expect(k8sClient.Get(context.Background(), types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}, updatedMachine)).To(Succeed())

		pausedCondition := findCondition(updatedMachine.GetConditions(), clusterv1.PausedCondition)
		g.Expect(pausedCondition).NotTo(BeNil(), "Expected Paused condition to be set")
		g.Expect(pausedCondition.Status).To(Equal(metav1.ConditionFalse), "Expected Paused condition to be False")
		g.Expect(pausedCondition.Reason).To(Equal(clusterv1.NotPausedReason), "Expected NotPaused reason")
	})
}

// findCondition returns the condition with the given type, or nil if not found.
//
//nolint:unparam
func findCondition(conditions []metav1.Condition, conditionType string) *metav1.Condition {
	for i := range conditions {
		if conditions[i].Type == conditionType {
			return &conditions[i]
		}
	}

	return nil
}

func Test_Machine_reconciliation_with_ipam_pool(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	const (
		mac      = "aa:bb:cc:dd:ee:ff"
		poolName = "lab-pool"
		address  = "10.1.40.32"
	)

	hardwareUUID := uuid.New().String()

	tinkerbellMachine := validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID)
	tinkerbellMachine.Spec.AddressFromPool = &ipamv1.IPPoolReference{APIGroup: "ipam.cluster.x-k8s.io", Kind: "InClusterIPPool", Name: poolName}

	// The Hardware knows its MAC but has no address: IPAM must supply it.
	hardware := validHardware(hardwareName, hardwareUUID, "")
	hardware.Spec.NetworkInterfaces = tinkv2.NetworkInterfaces{mac: {}}

	objects := []runtime.Object{
		tinkerbellMachine,
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		hardware,
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)
	ctx := context.Background()

	result, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred(), "waiting for an address is not an error")
	g.Expect(result.RequeueAfter).To(Equal(machine.IPAddressRequeueAfter))

	claimKey := types.NamespacedName{Name: hardwareName + "-" + poolName, Namespace: clusterNamespace}
	claim := &ipamv1.IPAddressClaim{}
	g.Expect(client.Get(ctx, claimKey, claim)).To(Succeed(), "first pass creates the claim")
	g.Expect(claim.Spec.ClusterName).To(Equal(clusterName))
	g.Expect(claim.Annotations).To(HaveKeyWithValue(machine.AnnotationMACAddress, mac))

	waiting := &infrastructurev1.TinkerbellMachine{}
	g.Expect(client.Get(ctx, types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}, waiting)).To(Succeed())
	g.Expect(waiting.Spec.HardwareName).To(Equal(hardwareName), "hardware selection is persisted while waiting")
	g.Expect(conditions.GetReason(waiting, infrastructurev1.IPAddressClaimedCondition)).To(Equal(infrastructurev1.WaitingForIPAddressReason))
	g.Expect(client.Get(ctx, types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}, &tinkv2.Workflow{})).NotTo(Succeed(),
		"no Workflow before the address is known")

	// Play the IPAM provider.
	ipAddress := &ipamv1.IPAddress{
		ObjectMeta: metav1.ObjectMeta{Name: claim.Name, Namespace: clusterNamespace},
		Spec: ipamv1.IPAddressSpec{
			ClaimRef: ipamv1.IPAddressClaimReference{Name: claim.Name},
			PoolRef:  claim.Spec.PoolRef,
			Address:  address,
			Prefix:   ptr.To[int32](24),
			Gateway:  "10.1.40.1",
		},
	}
	g.Expect(client.Create(ctx, ipAddress)).To(Succeed())
	claim.Status.AddressRef.Name = ipAddress.Name
	g.Expect(client.Status().Update(ctx, claim)).To(Succeed())

	_, err = reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	t.Run("reserves_the_address_on_the_hardware", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		updatedHardware := &tinkv2.Hardware{}
		g.Expect(client.Get(ctx, types.NamespacedName{Name: hardwareName, Namespace: clusterNamespace}, updatedHardware)).To(Succeed())
		g.Expect(updatedHardware.Spec.NetworkInterfaces[mac].IPAM).To(Equal(&tinkv2.IPAM{IPv4: &tinkv2.IPConfig{Address: address, Prefix: 24, Gateway: "10.1.40.1"}}))
	})

	t.Run("reports_the_address_and_condition", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		updatedMachine := &infrastructurev1.TinkerbellMachine{}
		g.Expect(client.Get(ctx, types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}, updatedMachine)).To(Succeed())
		g.Expect(updatedMachine.Status.Addresses).To(HaveLen(1))
		g.Expect(updatedMachine.Status.Addresses[0].Address).To(Equal(address))
		g.Expect(conditions.IsTrue(updatedMachine, infrastructurev1.IPAddressClaimedCondition)).To(BeTrue())
	})

	t.Run("continues_to_provisioning", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		g.Expect(client.Get(ctx, types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}, &tinkv2.Workflow{})).To(Succeed())
	})
}

func Test_Machine_reconciliation_releases_the_ipam_claim_on_removal(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	const (
		mac      = "aa:bb:cc:dd:ee:ff"
		poolName = "lab-pool"
	)

	hardwareUUID := uuid.New().String()

	tinkerbellMachine := validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID)
	tinkerbellMachine.Spec.AddressFromPool = &ipamv1.IPPoolReference{APIGroup: "ipam.cluster.x-k8s.io", Kind: "InClusterIPPool", Name: poolName}

	hardware := validHardware(hardwareName, hardwareUUID, "")
	hardware.Spec.NetworkInterfaces = tinkv2.NetworkInterfaces{mac: {}}

	objects := []runtime.Object{
		tinkerbellMachine,
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		hardware,
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)
	ctx := context.Background()

	_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	claimKey := types.NamespacedName{Name: hardwareName + "-" + poolName, Namespace: clusterNamespace}
	claim := &ipamv1.IPAddressClaim{}
	g.Expect(client.Get(ctx, claimKey, claim)).To(Succeed())

	ipAddress := &ipamv1.IPAddress{
		ObjectMeta: metav1.ObjectMeta{Name: claim.Name, Namespace: clusterNamespace},
		Spec: ipamv1.IPAddressSpec{
			ClaimRef: ipamv1.IPAddressClaimReference{Name: claim.Name},
			PoolRef:  claim.Spec.PoolRef,
			Address:  "10.1.40.32",
			Prefix:   ptr.To[int32](24),
		},
	}
	g.Expect(client.Create(ctx, ipAddress)).To(Succeed())
	claim.Status.AddressRef.Name = ipAddress.Name
	g.Expect(client.Status().Update(ctx, claim)).To(Succeed())

	_, err = reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	reserved := &tinkv2.Hardware{}
	g.Expect(client.Get(ctx, types.NamespacedName{Name: hardwareName, Namespace: clusterNamespace}, reserved)).To(Succeed())
	g.Expect(reserved.Spec.NetworkInterfaces[mac].IPAM).NotTo(BeNil(), "precondition: the address was reserved")

	updatedMachine := &infrastructurev1.TinkerbellMachine{}
	g.Expect(client.Get(ctx, types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}, updatedMachine)).To(Succeed())
	g.Expect(client.Delete(ctx, updatedMachine)).To(Succeed())

	_, err = reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	t.Run("deletes_the_claim", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		err := client.Get(ctx, claimKey, &ipamv1.IPAddressClaim{})
		g.Expect(apierrors.IsNotFound(err)).To(BeTrue(), "claim carries no other finalizer here, so it must be gone")
	})

	t.Run("clears_the_reservation", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		released := &tinkv2.Hardware{}
		g.Expect(client.Get(ctx, types.NamespacedName{Name: hardwareName, Namespace: clusterNamespace}, released)).To(Succeed())
		g.Expect(released.Spec.NetworkInterfaces).To(HaveKey(tinkv2.MAC(mac)), "only the reservation is cleared, not the interface")
		g.Expect(released.Spec.NetworkInterfaces[mac].IPAM).To(BeNil())
	})
}

// The record of a reset disk comes from the owning Machine, which the reconciler must hand to
// the deletion as it does to provisioning.
func Test_Machine_reconciliation_records_a_reset_disk_on_removal(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	const image = "factory.talos.dev/metal-installer/abc:v1.14.4"

	owner := validMachine(machineName, clusterNamespace, clusterName)
	owner.Annotations = map[string]string{machine.MachineReusableImageAnnotation: image}

	objects := []runtime.Object{
		validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, ""),
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, uuid.New().String(), hardwareIP),
		owner,
		validSecret(machineName, clusterNamespace),
	}

	client := kubernetesClientWithObjects(t, objects)

	_, err := reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	ctx := context.Background()

	tinkerbellMachine := &infrastructurev1.TinkerbellMachine{}
	g.Expect(client.Get(ctx, types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}, tinkerbellMachine)).To(Succeed())
	g.Expect(client.Delete(ctx, tinkerbellMachine)).To(Succeed())

	_, err = reconcileMachineWithClient(client, tinkerbellMachineName, clusterNamespace)
	g.Expect(err).NotTo(HaveOccurred())

	released := &tinkv2.Hardware{}
	g.Expect(client.Get(ctx, types.NamespacedName{Name: hardwareName, Namespace: clusterNamespace}, released)).To(Succeed())
	g.Expect(released.Annotations).To(HaveKeyWithValue(machine.HardwareReusableImageAnnotation, image))
	g.Expect(released.Annotations).To(HaveKeyWithValue(machine.HardwareReusableAddressAnnotation, hardwareIP))
}
