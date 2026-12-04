package machine_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	ipamv1 "sigs.k8s.io/cluster-api/api/ipam/v1beta2"
	clusterctlv1 "sigs.k8s.io/cluster-api/cmd/clusterctl/api/v1alpha3"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/machine"
)

func moveTestScheme(g Gomega) *runtime.Scheme {
	scheme := testScheme(g)
	g.Expect(controller.AddToSchemeBMC(scheme)).To(Succeed())

	return scheme
}

func moveTestClient(t *testing.T, objects ...client.Object) client.Client {
	t.Helper()

	return fake.NewClientBuilder().
		WithScheme(moveTestScheme(NewWithT(t))).
		WithObjects(objects...).
		WithStatusSubresource(&infrastructurev1.TinkerbellMachine{}, &infrastructurev1.TinkerbellCluster{}, &ipamv1.IPAddressClaim{}).
		Build()
}

func reconcileForMove(c client.Client, external bool) error {
	r := &machine.TinkerbellMachineReconciler{
		Client:             c,
		TinkerbellClient:   c,
		Scheme:             c.Scheme(),
		ExternalTinkerbell: external,
	}

	if _, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace},
	}); err != nil {
		return fmt.Errorf("reconciling: %w", err)
	}

	return nil
}

func setClusterPaused(g Gomega, c client.Client, paused bool) {
	cluster := &clusterv1.Cluster{}
	g.Expect(c.Get(context.Background(), types.NamespacedName{Name: clusterName, Namespace: clusterNamespace}, cluster)).To(Succeed())
	cluster.Spec.Paused = ptr.To(paused)
	g.Expect(c.Update(context.Background(), cluster)).To(Succeed())
}

func getMoveTestMachine(g Gomega, c client.Client) *infrastructurev1.TinkerbellMachine {
	tm := &infrastructurev1.TinkerbellMachine{}
	g.Expect(c.Get(context.Background(), types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}, tm)).To(Succeed())

	return tm
}

// ownerUIDs returns the UIDs of obj's owner references of kind TinkerbellMachine.
func ownerUIDs(obj client.Object) []types.UID {
	var uids []types.UID

	for _, ref := range obj.GetOwnerReferences() {
		if ref.Kind == "TinkerbellMachine" {
			uids = append(uids, ref.UID)
		}
	}

	return uids
}

// A clusterctl move deletes the source TinkerbellMachine after stripping its finalizers, so the
// garbage collector would delete every Tinkerbell object it owns, an in-flight Workflow included.
// CAPT keeps clusterctl move blocked until the paused machine owns none of them, and takes them
// back when the Cluster is unpaused without a move.
func Test_Machine_reconciliation_releases_ownership_for_clusterctl_move(t *testing.T) { //nolint:tparallel // the subtests are steps of one scenario
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	tm := validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID)

	machineLabels := map[string]string{
		machine.LabelMachineName:      tinkerbellMachineName,
		machine.LabelMachineNamespace: clusterNamespace,
	}
	ownedByMachine := []metav1.OwnerReference{{
		APIVersion:         infrastructurev1.GroupVersion.String(),
		Kind:               "TinkerbellMachine",
		Name:               tinkerbellMachineName,
		UID:                tm.UID,
		Controller:         ptr.To(true),
		BlockOwnerDeletion: ptr.To(true),
	}}

	job := &rufiov2.Job{ObjectMeta: metav1.ObjectMeta{
		Name: tinkerbellMachineName + "-poweroff", Namespace: clusterNamespace,
		Labels: machineLabels, OwnerReferences: ownedByMachine,
	}}

	otherUID := types.UID(uuid.New().String())
	otherWorkflow := &tinkv2.Workflow{ObjectMeta: metav1.ObjectMeta{
		Name: "other-machine", Namespace: clusterNamespace,
		Labels: map[string]string{machine.LabelMachineName: "other-machine", machine.LabelMachineNamespace: clusterNamespace},
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: infrastructurev1.GroupVersion.String(), Kind: "TinkerbellMachine",
			Name: "other-machine", UID: otherUID, Controller: ptr.To(true),
		}},
	}}

	c := moveTestClient(t,
		tm,
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
		job,
		otherWorkflow,
	)

	workflowKey := types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace}

	err := reconcileForMove(c, false)
	g.Expect(err).NotTo(HaveOccurred())

	g.Expect(getMoveTestMachine(g, c).Annotations).To(HaveKey(clusterctlv1.BlockMoveAnnotation),
		"a machine that may own Tinkerbell objects blocks clusterctl move")

	wf := &tinkv2.Workflow{}
	g.Expect(c.Get(context.Background(), workflowKey, wf)).To(Succeed())
	g.Expect(ownerUIDs(wf)).To(ConsistOf(tm.UID), "the Workflow is owned by the machine while not paused")

	t.Run("paused: owner references dropped, move unblocked", func(t *testing.T) { //nolint:paralleltest
		g := NewWithT(t)

		setClusterPaused(g, c, true)

		err := reconcileForMove(c, false)
		g.Expect(err).NotTo(HaveOccurred())

		got := getMoveTestMachine(g, c)
		g.Expect(got.Annotations).NotTo(HaveKey(clusterctlv1.BlockMoveAnnotation))
		g.Expect(got.Annotations).To(HaveKey(machine.OwnershipReleasedAnnotation))

		g.Expect(c.Get(context.Background(), workflowKey, wf)).To(Succeed())
		g.Expect(ownerUIDs(wf)).To(BeEmpty())
		g.Expect(wf.Labels).To(HaveKeyWithValue(machine.LabelMachineName, tinkerbellMachineName),
			"the labels still link the Workflow to the machine")

		tasks := &tinkv2.TaskList{}
		g.Expect(c.List(context.Background(), tasks, client.InNamespace(clusterNamespace), client.MatchingLabels(machineLabels))).To(Succeed())
		g.Expect(tasks.Items).NotTo(BeEmpty())

		for i := range tasks.Items {
			g.Expect(ownerUIDs(&tasks.Items[i])).To(BeEmpty(), "Task %s", tasks.Items[i].Name)
		}

		gotJob := &rufiov2.Job{}
		g.Expect(c.Get(context.Background(), client.ObjectKeyFromObject(job), gotJob)).To(Succeed())
		g.Expect(ownerUIDs(gotJob)).To(BeEmpty())

		gotOther := &tinkv2.Workflow{}
		g.Expect(c.Get(context.Background(), client.ObjectKeyFromObject(otherWorkflow), gotOther)).To(Succeed())
		g.Expect(ownerUIDs(gotOther)).To(ConsistOf(otherUID), "another machine's Workflow is not touched")
	})

	t.Run("unpaused without a move: ownership taken back", func(t *testing.T) { //nolint:paralleltest
		g := NewWithT(t)

		setClusterPaused(g, c, false)

		err := reconcileForMove(c, false)
		g.Expect(err).NotTo(HaveOccurred())

		got := getMoveTestMachine(g, c)
		g.Expect(got.Annotations).To(HaveKey(clusterctlv1.BlockMoveAnnotation))
		g.Expect(got.Annotations).NotTo(HaveKey(machine.OwnershipReleasedAnnotation))

		g.Expect(c.Get(context.Background(), workflowKey, wf)).To(Succeed())
		g.Expect(ownerUIDs(wf)).To(ConsistOf(tm.UID))

		gotJob := &rufiov2.Job{}
		g.Expect(c.Get(context.Background(), client.ObjectKeyFromObject(job), gotJob)).To(Succeed())
		g.Expect(ownerUIDs(gotJob)).To(ConsistOf(tm.UID))
	})
}

// After a move the TinkerbellMachine has a new UID. Taking ownership back replaces a reference to
// the machine of the same name left from before, instead of failing on a second controller.
func Test_Machine_reconciliation_adopts_over_a_stale_owner_reference(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	tm := validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID)
	tm.Annotations = map[string]string{machine.OwnershipReleasedAnnotation: "true"}

	job := &rufiov2.Job{ObjectMeta: metav1.ObjectMeta{
		Name: tinkerbellMachineName + "-poweroff", Namespace: clusterNamespace,
		Labels: map[string]string{machine.LabelMachineName: tinkerbellMachineName, machine.LabelMachineNamespace: clusterNamespace},
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: infrastructurev1.GroupVersion.String(), Kind: "TinkerbellMachine",
			Name: tinkerbellMachineName, UID: "uid-before-the-move", Controller: ptr.To(true),
		}},
	}}

	c := moveTestClient(t,
		tm,
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
		job,
	)

	err := reconcileForMove(c, false)
	g.Expect(err).NotTo(HaveOccurred())

	gotJob := &rufiov2.Job{}
	g.Expect(c.Get(context.Background(), client.ObjectKeyFromObject(job), gotJob)).To(Succeed())
	g.Expect(ownerUIDs(gotJob)).To(ConsistOf(tm.UID))
	g.Expect(getMoveTestMachine(g, c).Annotations).NotTo(HaveKey(machine.OwnershipReleasedAnnotation))
}

// With an external Tinkerbell cluster no owner reference can link a Tinkerbell object to the
// machine, so nothing needs to block clusterctl move; a block left from local mode is lifted.
func Test_Machine_reconciliation_external_mode_does_not_block_move(t *testing.T) {
	t.Parallel()

	t.Run("not paused", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		hardwareUUID := uuid.New().String()
		c := moveTestClient(t,
			validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID),
			validCluster(clusterName, clusterNamespace),
			validTinkerbellCluster(clusterName, clusterNamespace),
			validHardware(hardwareName, hardwareUUID, hardwareIP),
			validMachine(machineName, clusterNamespace, clusterName),
			validSecret(machineName, clusterNamespace),
		)

		_ = reconcileForMove(c, true)

		g.Expect(getMoveTestMachine(g, c).Annotations).NotTo(HaveKey(clusterctlv1.BlockMoveAnnotation))
	})

	t.Run("paused with a block left from local mode", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		hardwareUUID := uuid.New().String()
		tm := validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID)
		tm.Annotations = map[string]string{clusterctlv1.BlockMoveAnnotation: "true"}

		cluster := validCluster(clusterName, clusterNamespace)
		cluster.Spec.Paused = ptr.To(true)

		c := moveTestClient(t, tm, cluster, validMachine(machineName, clusterNamespace, clusterName))

		err := reconcileForMove(c, true)
		g.Expect(err).NotTo(HaveOccurred())

		got := getMoveTestMachine(g, c)
		g.Expect(got.Annotations).NotTo(HaveKey(clusterctlv1.BlockMoveAnnotation))
		g.Expect(got.Annotations).NotTo(HaveKey(machine.OwnershipReleasedAnnotation))
	})
}

// The owner references are dropped only after the machine records that they are released: if the
// annotation patch after the drop fails and the Cluster is unpaused before the retry, the machine
// still takes them back.
var errInjected = errors.New("injected failure")

func Test_Machine_reconciliation_records_the_release_before_dropping_owner_references(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	tm := validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID)

	job := &rufiov2.Job{ObjectMeta: metav1.ObjectMeta{
		Name: tinkerbellMachineName + "-poweroff", Namespace: clusterNamespace,
		Labels: map[string]string{
			machine.LabelMachineName:      tinkerbellMachineName,
			machine.LabelMachineNamespace: clusterNamespace,
		},
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: infrastructurev1.GroupVersion.String(), Kind: "TinkerbellMachine",
			Name: tinkerbellMachineName, UID: tm.UID, Controller: ptr.To(true), BlockOwnerDeletion: ptr.To(true),
		}},
	}}

	base := moveTestClient(t,
		tm,
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
		job,
	)

	// Once a Job lost its owner reference, TinkerbellMachine patches fail until healed.
	dropped, healed := false, false
	failing := interceptor.NewClient(base.(client.WithWatch), interceptor.Funcs{ //nolint:forcetypeassert // the fake client is a WithWatch
		Patch: func(ctx context.Context, cl client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			if _, ok := obj.(*infrastructurev1.TinkerbellMachine); ok && dropped && !healed {
				return errInjected
			}

			err := cl.Patch(ctx, obj, patch, opts...)
			if _, ok := obj.(*rufiov2.Job); ok && err == nil && len(ownerUIDs(obj)) == 0 {
				dropped = true
			}

			return err //nolint:wrapcheck // test double
		},
	})

	g.Expect(reconcileForMove(failing, false)).To(Succeed())
	g.Expect(getMoveTestMachine(g, base).Annotations).To(HaveKey(clusterctlv1.BlockMoveAnnotation))

	setClusterPaused(g, base, true)
	g.Expect(reconcileForMove(failing, false)).NotTo(Succeed(), "the annotation patch after the drop fails")

	got := &rufiov2.Job{}
	g.Expect(base.Get(context.Background(), client.ObjectKeyFromObject(job), got)).To(Succeed())
	g.Expect(ownerUIDs(got)).To(BeEmpty(), "the references were dropped")

	// Unpaused before the retry.
	healed = true
	setClusterPaused(g, base, false)
	g.Expect(reconcileForMove(failing, false)).To(Succeed())

	g.Expect(base.Get(context.Background(), client.ObjectKeyFromObject(job), got)).To(Succeed())
	g.Expect(ownerUIDs(got)).To(ConsistOf(tm.UID), "the machine took the Job back")

	annotations := getMoveTestMachine(g, base).Annotations
	g.Expect(annotations).To(HaveKey(clusterctlv1.BlockMoveAnnotation))
	g.Expect(annotations).NotTo(HaveKey(machine.OwnershipReleasedAnnotation))
}

// The objects a move must release are listed without the cache: a Workflow created in the
// reconcile just before the pause may not be cached yet, and would be garbage collected with the
// machine clusterctl move deletes. Here the cached client does not see the Workflow's labels.
func Test_Machine_reconciliation_lists_move_objects_through_the_API_reader(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	hardwareUUID := uuid.New().String()
	tm := validTinkerbellMachine(tinkerbellMachineName, clusterNamespace, machineName, hardwareUUID)

	newWorkflow := func(labels map[string]string) *tinkv2.Workflow {
		return &tinkv2.Workflow{ObjectMeta: metav1.ObjectMeta{
			Name: "fresh", Namespace: clusterNamespace, Labels: labels,
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: infrastructurev1.GroupVersion.String(), Kind: "TinkerbellMachine",
				Name: tinkerbellMachineName, UID: tm.UID, Controller: ptr.To(true),
			}},
		}}
	}

	cached := moveTestClient(t,
		tm,
		validCluster(clusterName, clusterNamespace),
		validTinkerbellCluster(clusterName, clusterNamespace),
		validHardware(hardwareName, hardwareUUID, hardwareIP),
		validMachine(machineName, clusterNamespace, clusterName),
		validSecret(machineName, clusterNamespace),
		newWorkflow(nil), // the stale cache: no labels yet
	)
	reader := moveTestClient(t, newWorkflow(map[string]string{
		machine.LabelMachineName:      tinkerbellMachineName,
		machine.LabelMachineNamespace: clusterNamespace,
	}))

	r := &machine.TinkerbellMachineReconciler{Client: cached, TinkerbellClient: cached, APIReader: reader, Scheme: cached.Scheme()}
	reconcile := func() {
		_, err := r.Reconcile(context.Background(), ctrl.Request{
			NamespacedName: types.NamespacedName{Name: tinkerbellMachineName, Namespace: clusterNamespace},
		})
		g.Expect(err).NotTo(HaveOccurred())
	}

	reconcile()
	setClusterPaused(g, cached, true)
	reconcile()

	got := &tinkv2.Workflow{}
	g.Expect(cached.Get(context.Background(), types.NamespacedName{Name: "fresh", Namespace: clusterNamespace}, got)).To(Succeed())
	g.Expect(ownerUIDs(got)).To(BeEmpty(), "the Workflow only the API reader sees is released")
}
