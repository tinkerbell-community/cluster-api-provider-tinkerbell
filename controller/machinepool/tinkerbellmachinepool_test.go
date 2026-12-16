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

package machinepool //nolint:testpackage // exercises removalOrder directly as well

import (
	"context"
	"slices"
	"testing"
	"time"

	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

const (
	testNamespace   = "default"
	testCluster     = "lab"
	testMachinePool = "workers"
	testPool        = "workers-tinkerbell"
	testSecret      = "workers-bootstrap-data"
	imageOld        = "factory.talos.dev/metal-installer/abc:v1.14.3"
	imageNew        = "factory.talos.dev/metal-installer/abc:v1.14.4"

	// holdFinalizer keeps a deleted Machine around the way Cluster API's own finalizer does while
	// it drains the node, so a test can see it being deleted.
	holdFinalizer = "test.cluster.x-k8s.io/hold"
)

type fixture struct {
	t  *testing.T
	g  Gomega
	cl client.Client
	r  *TinkerbellMachinePoolReconciler
}

type fixtureOptions struct {
	replicas int32

	// noBootstrapData leaves the MachinePool without a bootstrap data secret name.
	noBootstrapData bool

	// image is the installer image on the bootstrap data Secret; empty for none.
	image string

	// withoutFinalizer leaves the pool as Cluster API first creates it.
	withoutFinalizer bool
}

func poolConfig(selector string) infrastructurev1.TinkerbellMachineConfig {
	return infrastructurev1.TinkerbellMachineConfig{
		HardwareAffinity: &infrastructurev1.HardwareAffinity{
			Required: []infrastructurev1.HardwareAffinityTerm{{
				LabelSelector: metav1.LabelSelector{MatchLabels: map[string]string{"pool": selector}},
			}},
		},
	}
}

func newFixture(t *testing.T, opts fixtureOptions) *fixture {
	t.Helper()
	g := NewWithT(t)

	scheme := runtime.NewScheme()
	g.Expect(corev1.AddToScheme(scheme)).To(Succeed())
	g.Expect(clusterv1.AddToScheme(scheme)).To(Succeed())
	g.Expect(infrastructurev1.AddToScheme(scheme)).To(Succeed())

	machinePool := &clusterv1.MachinePool{
		ObjectMeta: metav1.ObjectMeta{
			Name:      testMachinePool,
			Namespace: testNamespace,
			UID:       "machinepool-uid",
			Labels:    map[string]string{clusterv1.ClusterNameLabel: testCluster},
		},
		Spec: clusterv1.MachinePoolSpec{
			ClusterName: testCluster,
			Replicas:    ptr.To(opts.replicas),
			Template: clusterv1.MachineTemplateSpec{
				Spec: clusterv1.MachineSpec{
					ClusterName: testCluster,
					InfrastructureRef: clusterv1.ContractVersionedObjectReference{
						APIGroup: infrastructurev1.GroupVersion.Group,
						Kind:     machinePoolKind,
						Name:     testPool,
					},
				},
			},
		},
	}

	if !opts.noBootstrapData {
		machinePool.Spec.Template.Spec.Bootstrap.DataSecretName = ptr.To(testSecret)
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      testSecret,
			Namespace: testNamespace,
			Labels:    map[string]string{clusterv1.ClusterNameLabel: testCluster},
		},
		Data: map[string][]byte{"value": []byte("machine: {}")},
	}

	if opts.image != "" {
		secret.Annotations = map[string]string{infrastructurev1.InstallerImageAnnotation: opts.image}
	}

	pool := &infrastructurev1.TinkerbellMachinePool{
		ObjectMeta: metav1.ObjectMeta{
			Name:      testPool,
			Namespace: testNamespace,
			UID:       "pool-uid",
			Labels:    map[string]string{clusterv1.ClusterNameLabel: testCluster},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: clusterv1.GroupVersion.String(),
				Kind:       "MachinePool",
				Name:       testMachinePool,
				UID:        "machinepool-uid",
			}},
		},
		Spec: infrastructurev1.TinkerbellMachinePoolSpec{TinkerbellMachineConfig: poolConfig("workers")},
	}

	if !opts.withoutFinalizer {
		pool.Finalizers = []string{infrastructurev1.MachinePoolFinalizer}
	}

	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(
			&clusterv1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: testCluster, Namespace: testNamespace}},
			machinePool,
			secret,
			pool,
		).
		WithStatusSubresource(&infrastructurev1.TinkerbellMachinePool{}, &infrastructurev1.TinkerbellMachine{}, &clusterv1.Machine{}).
		Build()

	return &fixture{t: t, g: g, cl: cl, r: &TinkerbellMachinePoolReconciler{Client: cl}}
}

func (f *fixture) reconcile() {
	f.t.Helper()

	_, err := f.r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Namespace: testNamespace, Name: testPool},
	})
	f.g.Expect(err).NotTo(HaveOccurred())
}

func (f *fixture) pool() *infrastructurev1.TinkerbellMachinePool {
	f.t.Helper()

	pool := &infrastructurev1.TinkerbellMachinePool{}
	f.g.Expect(f.cl.Get(context.Background(), types.NamespacedName{Namespace: testNamespace, Name: testPool}, pool)).To(Succeed())

	return pool
}

func (f *fixture) members() []infrastructurev1.TinkerbellMachine {
	f.t.Helper()

	var list infrastructurev1.TinkerbellMachineList
	f.g.Expect(f.cl.List(context.Background(), &list, client.InNamespace(testNamespace))).To(Succeed())

	slices.SortFunc(list.Items, func(a, b infrastructurev1.TinkerbellMachine) int {
		return a.CreationTimestamp.Compare(b.CreationTimestamp.Time)
	})

	return list.Items
}

// adopt does what Cluster API does for each TinkerbellMachine of a pool: it creates a Machine of
// the same name, which becomes the TinkerbellMachine's controller. Machines hold a finalizer like
// Cluster API's, so a deleted one stays visible while it would be draining.
func (f *fixture) adopt() {
	f.t.Helper()
	ctx := context.Background()

	for _, tm := range f.members() {
		if slices.ContainsFunc(tm.OwnerReferences, func(ref metav1.OwnerReference) bool { return ref.Kind == "Machine" }) {
			continue
		}

		machine := &clusterv1.Machine{
			ObjectMeta: metav1.ObjectMeta{
				Name:       tm.Name,
				Namespace:  testNamespace,
				Labels:     tm.Labels,
				Finalizers: []string{holdFinalizer},
			},
			Spec: clusterv1.MachineSpec{ClusterName: testCluster},
		}
		f.g.Expect(f.cl.Create(ctx, machine)).To(Succeed())

		tm.OwnerReferences = append(tm.OwnerReferences, metav1.OwnerReference{
			APIVersion: clusterv1.GroupVersion.String(),
			Kind:       "Machine",
			Name:       machine.Name,
			UID:        machine.UID,
			Controller: ptr.To(true),
		})
		f.g.Expect(f.cl.Update(ctx, &tm)).To(Succeed())
	}
}

// provision marks every TinkerbellMachine provisioned, as the TinkerbellMachine controller does
// once its Workflow succeeded, and gives it a provider ID.
func (f *fixture) provision() {
	f.t.Helper()
	ctx := context.Background()

	for _, tm := range f.members() {
		tm.Spec.ProviderID = "tinkerbell://hw/" + tm.Name
		f.g.Expect(f.cl.Update(ctx, &tm)).To(Succeed())

		tm.Status.Ready = true
		tm.Status.Initialization = &infrastructurev1.TinkerbellMachineInitializationStatus{Provisioned: ptr.To(true)}
		f.g.Expect(f.cl.Status().Update(ctx, &tm)).To(Succeed())
	}
}

// deletedMachines returns the names of the Machines being deleted.
func (f *fixture) deletedMachines() []string {
	f.t.Helper()

	var list clusterv1.MachineList
	f.g.Expect(f.cl.List(context.Background(), &list, client.InNamespace(testNamespace))).To(Succeed())

	var names []string

	for _, m := range list.Items {
		if !m.DeletionTimestamp.IsZero() {
			names = append(names, m.Name)
		}
	}

	return names
}

// finishDeletion lets every deleted Machine go and deletes its TinkerbellMachine, as Cluster API
// does once the node is drained and the infrastructure released.
func (f *fixture) finishDeletion() {
	f.t.Helper()
	ctx := context.Background()

	for _, name := range f.deletedMachines() {
		machine := &clusterv1.Machine{}
		f.g.Expect(f.cl.Get(ctx, types.NamespacedName{Namespace: testNamespace, Name: name}, machine)).To(Succeed())
		machine.Finalizers = nil
		f.g.Expect(f.cl.Update(ctx, machine)).To(Succeed())

		tm := &infrastructurev1.TinkerbellMachine{ObjectMeta: metav1.ObjectMeta{Namespace: testNamespace, Name: name}}
		f.g.Expect(client.IgnoreNotFound(f.cl.Delete(ctx, tm))).To(Succeed())
	}
}

func (f *fixture) setReplicas(n int32) {
	f.t.Helper()

	machinePool := &clusterv1.MachinePool{}
	f.g.Expect(f.cl.Get(context.Background(), types.NamespacedName{Namespace: testNamespace, Name: testMachinePool}, machinePool)).To(Succeed())
	machinePool.Spec.Replicas = ptr.To(n)
	f.g.Expect(f.cl.Update(context.Background(), machinePool)).To(Succeed())
}

func (f *fixture) setImage(image string) {
	f.t.Helper()

	secret := &corev1.Secret{}
	f.g.Expect(f.cl.Get(context.Background(), types.NamespacedName{Namespace: testNamespace, Name: testSecret}, secret)).To(Succeed())
	secret.Annotations = map[string]string{infrastructurev1.InstallerImageAnnotation: image}
	f.g.Expect(f.cl.Update(context.Background(), secret)).To(Succeed())
}

func (f *fixture) condition() *metav1.Condition {
	f.t.Helper()

	return apimeta.FindStatusCondition(f.pool().Status.Conditions, infrastructurev1.ReplicasReadyCondition)
}

func TestFirstReconcileOnlyAddsTheFinalizer(t *testing.T) {
	t.Parallel()

	f := newFixture(t, fixtureOptions{replicas: 2, withoutFinalizer: true})
	f.reconcile()

	f.g.Expect(f.pool().Finalizers).To(ContainElement(infrastructurev1.MachinePoolFinalizer))
	f.g.Expect(f.members()).To(BeEmpty(), "nothing is created before the finalizer that cleans it up is stored")
}

func TestScaleUpCreatesAMemberPerReplica(t *testing.T) {
	t.Parallel()

	f := newFixture(t, fixtureOptions{replicas: 3, image: imageOld})
	f.reconcile()

	members := f.members()
	f.g.Expect(members).To(HaveLen(3))

	for _, tm := range members {
		f.g.Expect(tm.Labels).To(HaveKeyWithValue(clusterv1.ClusterNameLabel, testCluster))
		f.g.Expect(tm.Labels).To(HaveKeyWithValue(clusterv1.MachinePoolNameLabel, testMachinePool))
		f.g.Expect(tm.Annotations).To(HaveKeyWithValue(infrastructurev1.PoolInstallerImageAnnotation, imageOld))
		f.g.Expect(tm.Spec.TinkerbellMachineConfig).To(Equal(poolConfig("workers")))
		f.g.Expect(tm.OwnerReferences).To(ConsistOf(HaveField("UID", types.UID("pool-uid"))))
		f.g.Expect(ptr.Deref(tm.OwnerReferences[0].Controller, false)).To(BeFalse(),
			"the Machine Cluster API creates becomes the controller")
	}

	pool := f.pool()
	f.g.Expect(pool.Status.InfrastructureMachineKind).To(Equal("TinkerbellMachine"))
	f.g.Expect(pool.Status.Initialization).NotTo(BeNil())
	f.g.Expect(pool.Status.Ready).To(BeTrue(), "Cluster API before v1.15 reads only status.ready")
	f.g.Expect(pool.Status.Initialization.Provisioned).To(HaveValue(BeTrue()),
		"a pool short of Hardware still counts as provisioned")

	// A second reconcile before anything changed creates nothing more.
	f.reconcile()
	f.g.Expect(f.members()).To(HaveLen(3))
}

func TestWaitsForBootstrapData(t *testing.T) {
	t.Parallel()

	f := newFixture(t, fixtureOptions{replicas: 2, noBootstrapData: true})
	f.reconcile()

	f.g.Expect(f.members()).To(BeEmpty())
	f.g.Expect(f.pool().Status.Initialization).To(BeNil())

	condition := f.condition()
	f.g.Expect(condition).NotTo(BeNil())
	f.g.Expect(condition.Reason).To(Equal(infrastructurev1.WaitingForBootstrapDataReason))
}

func TestStatusReportsTheReplicas(t *testing.T) {
	t.Parallel()

	f := newFixture(t, fixtureOptions{replicas: 2, image: imageOld})
	f.reconcile()
	f.adopt()
	f.provision()
	f.reconcile()

	pool := f.pool()
	members := f.members()
	f.g.Expect(pool.Spec.ProviderIDList).To(ConsistOf("tinkerbell://hw/"+members[0].Name, "tinkerbell://hw/"+members[1].Name))
	f.g.Expect(slices.IsSorted(pool.Spec.ProviderIDList)).To(BeTrue())
	f.g.Expect(pool.Status.Replicas).To(BeEquivalentTo(2))
	f.g.Expect(pool.Status.ReadyReplicas).To(BeEquivalentTo(2))
	f.g.Expect(pool.Status.UpToDateReplicas).To(BeEquivalentTo(2))

	condition := f.condition()
	f.g.Expect(condition).NotTo(BeNil())
	f.g.Expect(condition.Status).To(Equal(metav1.ConditionTrue))
}

func TestScaleDownDeletesMachines(t *testing.T) {
	t.Parallel()

	f := newFixture(t, fixtureOptions{replicas: 3})
	f.reconcile()
	f.adopt()
	f.provision()

	f.setReplicas(1)
	f.reconcile()

	f.g.Expect(f.deletedMachines()).To(HaveLen(2), "replicas go through their Machines, so nodes are drained")
	f.g.Expect(f.members()).To(HaveLen(3), "the TinkerbellMachines go only once Cluster API deleted them")

	// Reconciling again while they drain removes no further replica.
	f.reconcile()
	f.g.Expect(f.deletedMachines()).To(HaveLen(2))
}

// markUnhealthy sets the conditions a MachineHealthCheck sets on a Machine it wants its owner to
// remediate.
func (f *fixture) markUnhealthy(name string) {
	f.t.Helper()
	ctx := context.Background()

	machine := &clusterv1.Machine{}
	f.g.Expect(f.cl.Get(ctx, types.NamespacedName{Namespace: testNamespace, Name: name}, machine)).To(Succeed())
	machine.Status.Conditions = []metav1.Condition{
		{Type: clusterv1.MachineHealthCheckSucceededCondition, Status: metav1.ConditionFalse, Reason: "UnhealthyNode"},
		{Type: clusterv1.MachineOwnerRemediatedCondition, Status: metav1.ConditionFalse, Reason: "WaitingForRemediation"},
	}
	f.g.Expect(f.cl.Status().Update(ctx, machine)).To(Succeed())
}

func TestUnhealthyReplicaIsReplaced(t *testing.T) {
	t.Parallel()

	f := newFixture(t, fixtureOptions{replicas: 2})
	f.reconcile()
	f.adopt()
	f.provision()

	unhealthy := f.members()[0].Name
	f.markUnhealthy(unhealthy)
	f.reconcile()

	f.g.Expect(f.deletedMachines()).To(ConsistOf(unhealthy), "a MachinePool Machine is remediated by its owner")
	f.g.Expect(f.members()).To(HaveLen(3), "its replacement is created straight away")
}

func TestHealthCheckWithoutRemediationRequestRemovesNothing(t *testing.T) {
	t.Parallel()

	f := newFixture(t, fixtureOptions{replicas: 2})
	f.reconcile()
	f.adopt()
	f.provision()

	ctx := context.Background()
	machine := &clusterv1.Machine{}
	f.g.Expect(f.cl.Get(ctx, types.NamespacedName{Namespace: testNamespace, Name: f.members()[0].Name}, machine)).To(Succeed())
	machine.Status.Conditions = []metav1.Condition{
		{Type: clusterv1.MachineHealthCheckSucceededCondition, Status: metav1.ConditionFalse, Reason: "UnhealthyNode"},
	}
	f.g.Expect(f.cl.Status().Update(ctx, machine)).To(Succeed())
	f.reconcile()

	f.g.Expect(f.deletedMachines()).To(BeEmpty(), "only an OwnerRemediated request hands remediation to the pool")
}

func TestScaleDownWaitsForTheMachineOfAReplica(t *testing.T) {
	t.Parallel()

	f := newFixture(t, fixtureOptions{replicas: 2})
	f.reconcile()

	f.setReplicas(1)
	f.reconcile()

	f.g.Expect(f.members()).To(HaveLen(2), "a replica without a Machine yet is not deleted from under Cluster API")
}

func TestRemovalOrder(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	at := func(minute int) metav1.Time {
		return metav1.NewTime(time.Date(2026, 12, 15, 10, minute, 0, 0, time.UTC))
	}

	m := func(name string, created metav1.Time, mutate func(*member)) member {
		mem := member{
			tm: &infrastructurev1.TinkerbellMachine{
				ObjectMeta: metav1.ObjectMeta{Name: name, CreationTimestamp: created},
			},
			provisioned: true,
			upToDate:    true,
		}
		if mutate != nil {
			mutate(&mem)
		}

		return mem
	}

	members := []member{
		m("old", at(1), nil),
		m("new", at(5), nil),
		m("outdated", at(2), func(m *member) { m.upToDate = false }),
		m("provisioning", at(3), func(m *member) { m.provisioned = false }),
		m("requested", at(0), func(m *member) { m.deleteRequested = true }),
		m("unhealthy", at(4), func(m *member) { m.unhealthy = true }),
	}

	slices.SortFunc(members, removalOrder)

	names := make([]string, 0, len(members))
	for _, mem := range members {
		names = append(names, mem.tm.Name)
	}

	g.Expect(names).To(Equal([]string{"requested", "unhealthy", "provisioning", "outdated", "new", "old"}))
}

func TestConfigurationChangeReplacesOneReplicaAtATime(t *testing.T) {
	t.Parallel()

	f := newFixture(t, fixtureOptions{replicas: 2})
	f.reconcile()
	f.adopt()
	f.provision()

	pool := f.pool()
	pool.Spec.TinkerbellMachineConfig = poolConfig("workers-v2")
	f.g.Expect(f.cl.Update(context.Background(), pool)).To(Succeed())

	f.reconcile()

	replaced := f.deletedMachines()
	f.g.Expect(replaced).To(HaveLen(1), "only one replica is replaced at a time")

	// The replacement is created at once and claims Hardware as soon as there is any; nothing
	// else is replaced while the first one drains.
	f.reconcile()
	f.g.Expect(f.deletedMachines()).To(Equal(replaced))
	f.g.Expect(f.members()).To(HaveLen(3))

	f.finishDeletion()
	f.reconcile()

	members := f.members()
	f.g.Expect(members).To(HaveLen(2))

	var remaining string

	for _, tm := range members {
		if tm.Spec.HardwareAffinity.Required[0].LabelSelector.MatchLabels["pool"] == "workers" {
			remaining = tm.Name
		}
	}

	f.g.Expect(remaining).NotTo(BeEmpty(), "one replica still has the old configuration")
	f.g.Expect(members).To(ContainElement(HaveField("Spec.TinkerbellMachineConfig", Equal(poolConfig("workers-v2")))),
		"the replacement has the new configuration")

	// The replacement has not provisioned yet, so the second replica waits for it.
	f.adopt()
	f.reconcile()
	f.g.Expect(f.deletedMachines()).To(BeEmpty())

	f.provision()
	f.reconcile()
	f.g.Expect(f.deletedMachines()).To(Equal([]string{remaining}))
}

func TestDeprovisionAndReuseChangesUpdateReplicasInPlace(t *testing.T) {
	t.Parallel()

	f := newFixture(t, fixtureOptions{replicas: 2})
	f.reconcile()
	f.adopt()
	f.provision()

	deprovision := &infrastructurev1.Deprovision{
		Tasks:          []infrastructurev1.MachineTask{{Name: "wipe"}},
		TimeoutSeconds: 600,
	}

	pool := f.pool()
	pool.Spec.Deprovision = deprovision
	pool.Spec.ReuseInstalledImage = true
	f.g.Expect(f.cl.Update(context.Background(), pool)).To(Succeed())
	f.reconcile()

	f.g.Expect(f.deletedMachines()).To(BeEmpty(), "neither is read on a provisioned machine, so no replica is replaced for them")

	for _, tm := range f.members() {
		f.g.Expect(tm.Spec.Deprovision).To(Equal(deprovision), "replica %s", tm.Name)
		f.g.Expect(tm.Spec.ReuseInstalledImage).To(BeTrue(), "replica %s", tm.Name)
	}

	f.g.Expect(f.pool().Status.UpToDateReplicas).To(BeEquivalentTo(2))
}

func TestInstallerImageChangeReplacesReplicas(t *testing.T) {
	t.Parallel()

	f := newFixture(t, fixtureOptions{replicas: 1, image: imageOld})
	f.reconcile()
	f.adopt()
	f.provision()

	f.reconcile()
	f.g.Expect(f.deletedMachines()).To(BeEmpty(), "an up-to-date replica stays")

	f.setImage(imageNew)
	f.reconcile()
	f.g.Expect(f.deletedMachines()).To(HaveLen(1), "a replica that installed the old image is re-imaged")

	f.finishDeletion()
	f.reconcile()

	members := f.members()
	f.g.Expect(members).To(HaveLen(1))
	f.g.Expect(members[0].Annotations).To(HaveKeyWithValue(infrastructurev1.PoolInstallerImageAnnotation, imageNew))
}

// A bootstrap provider that names no image says nothing about what a replica installed.
func TestNoInstallerImageReplacesNothing(t *testing.T) {
	t.Parallel()

	f := newFixture(t, fixtureOptions{replicas: 1, image: imageOld})
	f.reconcile()
	f.adopt()
	f.provision()

	secret := &corev1.Secret{}
	f.g.Expect(f.cl.Get(context.Background(), types.NamespacedName{Namespace: testNamespace, Name: testSecret}, secret)).To(Succeed())
	secret.Annotations = nil
	f.g.Expect(f.cl.Update(context.Background(), secret)).To(Succeed())

	f.reconcile()
	f.g.Expect(f.deletedMachines()).To(BeEmpty())
}

func TestDeletionRemovesEveryReplica(t *testing.T) {
	t.Parallel()

	f := newFixture(t, fixtureOptions{replicas: 2})
	f.reconcile()
	f.adopt()

	// One more replica that Cluster API never created a Machine for.
	f.setReplicas(3)
	f.reconcile()
	f.g.Expect(f.members()).To(HaveLen(3))

	f.g.Expect(f.cl.Delete(context.Background(), f.pool())).To(Succeed())
	f.reconcile()

	f.g.Expect(f.deletedMachines()).To(HaveLen(2), "replicas with a Machine are drained through it")
	f.g.Expect(f.members()).To(HaveLen(2), "the replica without a Machine is deleted directly")
	f.g.Expect(f.pool().Finalizers).To(ContainElement(infrastructurev1.MachinePoolFinalizer),
		"the pool stays while its replicas are deleted")

	f.finishDeletion()
	f.reconcile()

	err := f.cl.Get(context.Background(), types.NamespacedName{Namespace: testNamespace, Name: testPool}, &infrastructurev1.TinkerbellMachinePool{})
	f.g.Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the pool goes once its replicas are gone")
}
