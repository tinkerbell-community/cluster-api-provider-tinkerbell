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

package remediation_test

import (
	"context"
	"fmt"
	"testing"
	"time"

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
	clusterctlv1 "sigs.k8s.io/cluster-api/cmd/clusterctl/api/v1alpha3"
	"sigs.k8s.io/cluster-api/controllers/clustercache"
	"sigs.k8s.io/cluster-api/util/conditions"
	v1beta1conditions "sigs.k8s.io/cluster-api/util/conditions/deprecated/v1beta1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/remediation"
)

const (
	ns          = "default"
	clusterName = "c"
	machineName = "m"
	nodeName    = "node-1"
	hwName      = "hw"
)

// now is the fixed clock the tests run at.
func now() time.Time {
	return time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
}

type fixture struct {
	mgmt     client.Client
	workload client.Client
	r        *remediation.Reconciler
}

type options struct {
	withoutBMC      bool
	paused          bool
	unreachable     bool
	retryLimit      int32
	status          infrastructurev1.TinkerbellRemediationStatus
	deleting        bool
	deleteForMove   bool
	nodeTainted     bool
	machineDeleting bool
	withoutCluster  bool
}

// remUID is the UID of the fixture's TinkerbellRemediation; its Jobs are named after it.
const remUID = "11111111-2222-3333-4444-555555555555"

// jobName is the name of a power-cycle step's Job.
func jobName(retry int, suffix string) string {
	return fmt.Sprintf("%s-remediation-11111111-%d%s", machineName, retry, suffix)
}

func scheme(g Gomega) *runtime.Scheme {
	s := runtime.NewScheme()
	g.Expect(infrastructurev1.AddToScheme(s)).To(Succeed())
	g.Expect(clusterv1.AddToScheme(s)).To(Succeed())
	g.Expect(corev1.AddToScheme(s)).To(Succeed())
	g.Expect(controller.AddToSchemeTinkerbell(s)).To(Succeed())
	g.Expect(controller.AddToSchemeBMC(s)).To(Succeed())

	return s
}

func newFixture(t *testing.T, o options) *fixture {
	t.Helper()
	g := NewWithT(t)

	cluster := &clusterv1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: clusterName, Namespace: ns},
		Spec:       clusterv1.ClusterSpec{Paused: ptr.To(o.paused)},
	}

	machine := &clusterv1.Machine{
		ObjectMeta: metav1.ObjectMeta{
			Name: machineName, Namespace: ns, UID: "machine-uid",
			Labels: map[string]string{clusterv1.ClusterNameLabel: clusterName},
		},
		Spec: clusterv1.MachineSpec{
			ClusterName:       clusterName,
			InfrastructureRef: clusterv1.ContractVersionedObjectReference{Name: "tm", Kind: "TinkerbellMachine", APIGroup: infrastructurev1.GroupVersion.Group},
		},
		Status: clusterv1.MachineStatus{NodeRef: clusterv1.MachineNodeReference{Name: nodeName}},
	}

	tm := &infrastructurev1.TinkerbellMachine{
		ObjectMeta: metav1.ObjectMeta{Name: "tm", Namespace: ns},
		Spec:       infrastructurev1.TinkerbellMachineSpec{HardwareName: hwName},
		Status: infrastructurev1.TinkerbellMachineStatus{
			TargetNamespace: ns,
			Initialization:  &infrastructurev1.TinkerbellMachineInitializationStatus{Provisioned: ptr.To(true)},
		},
	}

	hw := &tinkv2.Hardware{ObjectMeta: metav1.ObjectMeta{Name: hwName, Namespace: ns}}
	if !o.withoutBMC {
		hw.Spec.BMC = &tinkv2.BMC{Connection: &rufiov2.Connection{Host: "10.0.0.1"}}
	}

	limit := o.retryLimit
	if limit == 0 {
		limit = 1
	}

	rem := &infrastructurev1.TinkerbellRemediation{
		ObjectMeta: metav1.ObjectMeta{
			Name: machineName, Namespace: ns, UID: remUID,
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: clusterv1.GroupVersion.String(), Kind: "Machine", Name: machineName, UID: "machine-uid",
			}},
		},
		Spec: infrastructurev1.TinkerbellRemediationSpec{Strategy: infrastructurev1.RemediationStrategy{
			Type: infrastructurev1.RemediationTypeReboot, RetryLimit: limit, TimeoutSeconds: 600,
		}},
		Status: o.status,
	}

	if o.deleteForMove {
		rem.Annotations = map[string]string{clusterctlv1.DeleteForMoveAnnotation: "true"}
	}

	if o.deleting {
		rem.Finalizers = []string{infrastructurev1.RemediationFinalizer}
		rem.DeletionTimestamp = &metav1.Time{Time: now()}
	}

	if o.machineDeleting {
		machine.Finalizers = []string{"test"}
		machine.DeletionTimestamp = &metav1.Time{Time: now()}
	}

	objects := []client.Object{machine, tm, hw, rem}
	if !o.withoutCluster {
		objects = append(objects, cluster)
	}

	s := scheme(g)
	mgmt := fake.NewClientBuilder().WithScheme(s).
		WithObjects(objects...).
		WithStatusSubresource(&infrastructurev1.TinkerbellRemediation{}, &clusterv1.Machine{}, &rufiov2.Job{}).
		Build()

	node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: nodeName}}
	if o.nodeTainted {
		node.Spec.Taints = []corev1.Taint{remediation.OutOfServiceTaint()}
	}

	workload := fake.NewClientBuilder().WithScheme(s).WithObjects(node).Build()

	cache := clustercache.NewFakeClusterCache(workload, client.ObjectKey{Namespace: ns, Name: clusterName})
	if o.unreachable {
		cache = clustercache.NewFakeEmptyClusterCache()
	}

	return &fixture{
		mgmt:     mgmt,
		workload: workload,
		r: &remediation.Reconciler{
			Client:           mgmt,
			TinkerbellClient: mgmt,
			ClusterCache:     cache,
			Now:              now,
		},
	}
}

func (f *fixture) reconcile(g Gomega) ctrl.Result {
	res, err := f.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: machineName, Namespace: ns}})
	g.Expect(err).NotTo(HaveOccurred())

	return res
}

func (f *fixture) remediation(g Gomega) *infrastructurev1.TinkerbellRemediation {
	rem := &infrastructurev1.TinkerbellRemediation{}
	g.Expect(f.mgmt.Get(context.Background(), types.NamespacedName{Name: machineName, Namespace: ns}, rem)).To(Succeed())

	return rem
}

func (f *fixture) job(g Gomega, name string) *rufiov2.Job {
	job := &rufiov2.Job{}
	g.Expect(f.mgmt.Get(context.Background(), types.NamespacedName{Name: name, Namespace: ns}, job)).To(Succeed())

	return job
}

func (f *fixture) completeJob(g Gomega, name string) {
	job := f.job(g, name)
	job.Status.Conditions = []rufiov2.Condition{{Type: rufiov2.ConditionTypeCompleted, Status: rufiov2.ConditionStatusTrue}}
	g.Expect(f.mgmt.Status().Update(context.Background(), job)).To(Succeed())
}

func (f *fixture) node(g Gomega) *corev1.Node {
	node := &corev1.Node{}
	g.Expect(f.workload.Get(context.Background(), client.ObjectKey{Name: nodeName}, node)).To(Succeed())

	return node
}

func expectEscalated(g Gomega, f *fixture) {
	machine := &clusterv1.Machine{}
	g.Expect(f.mgmt.Get(context.Background(), types.NamespacedName{Name: machineName, Namespace: ns}, machine)).To(Succeed())

	owner := conditions.Get(machine, clusterv1.MachineOwnerRemediatedCondition)
	g.Expect(owner).NotTo(BeNil(), "the owner is asked to remediate")
	g.Expect(owner.Status).To(Equal(metav1.ConditionFalse))
	g.Expect(owner.Reason).To(Equal(clusterv1.MachineOwnerRemediatedWaitingForRemediationReason))
	g.Expect(v1beta1conditions.IsFalse(machine, clusterv1.MachineOwnerRemediatedV1Beta1Condition)).To(BeTrue(),
		"owners still reading v1beta1 conditions see it too")

	g.Expect(f.remediation(g).Status.Phase).To(Equal(infrastructurev1.RemediationPhaseEscalated))
}

func TestRemediationEscalatesWithoutBMC(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	f := newFixture(t, options{withoutBMC: true})
	f.reconcile(g)

	expectEscalated(g, f)

	jobs := &rufiov2.JobList{}
	g.Expect(f.mgmt.List(context.Background(), jobs)).To(Succeed())
	g.Expect(jobs.Items).To(BeEmpty())
}

func TestRemediationPowersOffThenOn(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	f := newFixture(t, options{})

	res := f.reconcile(g)
	g.Expect(res.RequeueAfter).To(BeNumerically(">", 0))
	g.Expect(f.remediation(g).Status.Phase).To(Equal(infrastructurev1.RemediationPhaseRunning))
	g.Expect(f.remediation(g).Finalizers).To(ContainElement(infrastructurev1.RemediationFinalizer))

	off := f.job(g, jobName(0, ""))
	g.Expect(off.Spec.HardwareRef.Name).To(Equal(hwName))
	g.Expect(off.Spec.Operations).To(HaveLen(1))
	g.Expect(*off.Spec.Operations[0].PowerAction).To(Equal(rufiov2.PowerActionHardOff))

	// Still powering off: nothing else happens.
	f.reconcile(g)
	g.Expect(f.node(g).Spec.Taints).To(BeEmpty())

	f.completeJob(g, jobName(0, ""))
	f.reconcile(g)

	g.Expect(f.node(g).Spec.Taints).To(ContainElement(remediation.OutOfServiceTaint()))
	g.Expect(f.remediation(g).Status.OutOfServiceTaintAdded).To(BeTrue())

	on := f.job(g, jobName(0, "-on"))
	g.Expect(*on.Spec.Operations[0].PowerAction).To(Equal(rufiov2.PowerActionOn))

	f.completeJob(g, jobName(0, "-on"))
	f.reconcile(g)

	rem := f.remediation(g)
	g.Expect(rem.Status.Phase).To(Equal(infrastructurev1.RemediationPhaseWaiting))
	g.Expect(rem.Status.LastRemediated).NotTo(BeNil())
	g.Expect(rem.Status.LastRemediated.Time).To(BeTemporally("==", now()))
}

func TestRemediationSkipsTaintWhenClusterUnreachable(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	f := newFixture(t, options{unreachable: true})

	f.reconcile(g)
	f.completeJob(g, jobName(0, ""))
	f.reconcile(g)

	g.Expect(f.remediation(g).Status.OutOfServiceTaintAdded).To(BeFalse())
	f.job(g, jobName(0, "-on")) // powered on anyway
}

func TestRemediationRetriesAfterTimeout(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	f := newFixture(t, options{retryLimit: 2, status: infrastructurev1.TinkerbellRemediationStatus{
		Phase:          infrastructurev1.RemediationPhaseWaiting,
		LastRemediated: &metav1.Time{Time: now().Add(-601 * time.Second)},
	}})

	f.reconcile(g)

	rem := f.remediation(g)
	g.Expect(rem.Status.RetryCount).To(BeEquivalentTo(1))
	g.Expect(rem.Status.Phase).To(Equal(infrastructurev1.RemediationPhaseRunning))
	f.job(g, jobName(1, ""))
}

func TestRemediationKeepsWaitingBeforeTheTimeout(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	f := newFixture(t, options{status: infrastructurev1.TinkerbellRemediationStatus{
		Phase:          infrastructurev1.RemediationPhaseWaiting,
		LastRemediated: &metav1.Time{Time: now().Add(-100 * time.Second)},
	}})

	res := f.reconcile(g)
	g.Expect(res.RequeueAfter).To(BeNumerically("~", 500*time.Second, time.Second))
	g.Expect(f.remediation(g).Status.Phase).To(Equal(infrastructurev1.RemediationPhaseWaiting))
}

func TestRemediationEscalatesAfterLastRetry(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	f := newFixture(t, options{retryLimit: 1, status: infrastructurev1.TinkerbellRemediationStatus{
		Phase:          infrastructurev1.RemediationPhaseWaiting,
		LastRemediated: &metav1.Time{Time: now().Add(-601 * time.Second)},
	}})

	f.reconcile(g)
	expectEscalated(g, f)
}

func TestRemediationDeletionRemovesTaint(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	f := newFixture(t, options{deleting: true, nodeTainted: true, status: infrastructurev1.TinkerbellRemediationStatus{
		Phase:                  infrastructurev1.RemediationPhaseWaiting,
		OutOfServiceTaintAdded: true,
	}})

	f.reconcile(g)

	g.Expect(f.node(g).Spec.Taints).To(BeEmpty())

	err := f.mgmt.Get(context.Background(), types.NamespacedName{Name: machineName, Namespace: ns}, &infrastructurev1.TinkerbellRemediation{})
	g.Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the finalizer is removed and the object goes")
}

func TestRemediationWaitsWhilePaused(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	f := newFixture(t, options{paused: true})
	f.reconcile(g)

	g.Expect(f.remediation(g).Status.Phase).To(BeEmpty())

	jobs := &rufiov2.JobList{}
	g.Expect(f.mgmt.List(context.Background(), jobs)).To(Succeed())
	g.Expect(jobs.Items).To(BeEmpty())
}

func TestRemediationOfASecondEpisodePowerCyclesAgain(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	f := newFixture(t, options{})
	ctx := context.Background()

	// The first remediation power cycles the machine, which recovers: the MachineHealthCheck
	// deletes the remediation.
	f.reconcile(g)
	f.completeJob(g, jobName(0, ""))
	f.reconcile(g)
	f.completeJob(g, jobName(0, "-on"))
	f.reconcile(g)
	g.Expect(f.remediation(g).Status.Phase).To(Equal(infrastructurev1.RemediationPhaseWaiting))

	g.Expect(f.mgmt.Delete(ctx, f.remediation(g))).To(Succeed())
	f.reconcile(g)

	// The machine fails again: a new remediation of the same name, with a new UID.
	second := &infrastructurev1.TinkerbellRemediation{
		ObjectMeta: metav1.ObjectMeta{
			Name: machineName, Namespace: ns, UID: "22222222-0000-0000-0000-000000000000",
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: clusterv1.GroupVersion.String(), Kind: "Machine", Name: machineName, UID: "machine-uid",
			}},
		},
		Spec: infrastructurev1.TinkerbellRemediationSpec{Strategy: infrastructurev1.RemediationStrategy{
			Type: infrastructurev1.RemediationTypeReboot, RetryLimit: 1, TimeoutSeconds: 600,
		}},
	}
	g.Expect(f.mgmt.Create(ctx, second)).To(Succeed())

	f.reconcile(g)

	g.Expect(f.remediation(g).Status.Phase).To(Equal(infrastructurev1.RemediationPhaseRunning),
		"the Jobs of the first remediation do not count for the second")
	f.job(g, machineName+"-remediation-22222222-0")
}

func TestRemediationLeavesADeletingMachineAlone(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	f := newFixture(t, options{machineDeleting: true})
	f.reconcile(g)

	jobs := &rufiov2.JobList{}
	g.Expect(f.mgmt.List(context.Background(), jobs)).To(Succeed())
	g.Expect(jobs.Items).To(BeEmpty(), "a Machine being deleted is not power cycled")
	g.Expect(f.remediation(g).Status.Phase).NotTo(Equal(infrastructurev1.RemediationPhaseEscalated))
}

func TestRemediationWithoutTheClusterObject(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	f := newFixture(t, options{withoutCluster: true})
	g.Expect(func() { f.reconcile(g) }).NotTo(Panic())
	f.job(g, jobName(0, ""))
}

func TestMachineToRemediation(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	reqs := remediation.MachineToRemediation(context.Background(), &clusterv1.Machine{ObjectMeta: metav1.ObjectMeta{Name: machineName, Namespace: ns}})
	g.Expect(reqs).To(HaveLen(1))
	g.Expect(reqs[0].NamespacedName).To(Equal(types.NamespacedName{Name: machineName, Namespace: ns}))
}

// moveRemediation stands in for clusterctl move: it recreates the remediation with its metadata
// and spec, under a new UID and without its status, which clusterctl never restores.
func (f *fixture) moveRemediation(g Gomega, uid types.UID) {
	ctx := context.Background()

	old := f.remediation(g)
	moved := &infrastructurev1.TinkerbellRemediation{
		ObjectMeta: metav1.ObjectMeta{
			Name: old.Name, Namespace: old.Namespace, UID: uid,
			Labels: old.Labels, Annotations: old.Annotations,
			OwnerReferences: old.OwnerReferences, Finalizers: old.Finalizers,
		},
		Spec: old.Spec,
	}

	old.Finalizers = nil
	g.Expect(f.mgmt.Update(ctx, old)).To(Succeed())
	g.Expect(f.mgmt.Delete(ctx, old)).To(Succeed())
	g.Expect(f.mgmt.Create(ctx, moved)).To(Succeed())
}

// A remediation moved by clusterctl move carries on where it was: it follows the same Jobs, still
// removes the taint it added, and does not power cycle a waiting machine again.
func TestRemediationSurvivesClusterctlMove(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	f := newFixture(t, options{retryLimit: 2})

	// Moved after the power off, with the Node fenced and the power on under way.
	f.reconcile(g)
	f.completeJob(g, jobName(0, ""))
	f.reconcile(g)
	g.Expect(f.remediation(g).Status.OutOfServiceTaintAdded).To(BeTrue())

	f.moveRemediation(g, "99999999-0000-0000-0000-000000000000")
	f.completeJob(g, jobName(0, "-on"))
	f.reconcile(g)

	rem := f.remediation(g)
	g.Expect(rem.Status.Phase).To(Equal(infrastructurev1.RemediationPhaseWaiting), "the moved remediation follows the same Jobs")
	g.Expect(rem.Status.OutOfServiceTaintAdded).To(BeTrue(), "and still removes the taint it added")

	jobs := &rufiov2.JobList{}
	g.Expect(f.mgmt.List(context.Background(), jobs)).To(Succeed())
	g.Expect(jobs.Items).To(HaveLen(2), "no power cycle starts over")

	// Moved again while it waits: the wait goes on.
	f.moveRemediation(g, "88888888-0000-0000-0000-000000000000")
	res := f.reconcile(g)

	rem = f.remediation(g)
	g.Expect(rem.Status.Phase).To(Equal(infrastructurev1.RemediationPhaseWaiting))
	g.Expect(rem.Status.LastRemediated).NotTo(BeNil())
	g.Expect(rem.Status.LastRemediated.Time).To(BeTemporally("==", now()))
	g.Expect(res.RequeueAfter).To(BeNumerically(">", 0))

	g.Expect(f.mgmt.List(context.Background(), jobs)).To(Succeed())
	g.Expect(jobs.Items).To(HaveLen(2), "a waiting machine is not power cycled again")
}

// A remediation moved while Escalated asks the owner again: the Machine's status, with the
// condition that tells its MachineSet to replace it, does not survive the move, and the
// MachineHealthCheck leaves a Machine with a remediation alone.
func TestEscalatedRemediationAsksTheOwnerAgainAfterMove(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	f := newFixture(t, options{withoutBMC: true})
	f.reconcile(g)
	expectEscalated(g, f)

	f.moveRemediation(g, "99999999-0000-0000-0000-000000000000")

	// The move recreates the Machine without its status.
	machine := &clusterv1.Machine{}
	g.Expect(f.mgmt.Get(context.Background(), types.NamespacedName{Name: machineName, Namespace: ns}, machine)).To(Succeed())
	machine.Status.Conditions = nil
	machine.Status.Deprecated = nil
	g.Expect(f.mgmt.Status().Update(context.Background(), machine)).To(Succeed())

	f.reconcile(g)
	expectEscalated(g, f)
	g.Expect(f.remediation(g).Status.Message).NotTo(BeEmpty())
}

// clusterctl move deletes the source remediation while its finalizer is still on, to remove it
// afterwards. The moved remediation carries on with the fence, so the source does not lift it.
func TestRemediationDeletedForMoveKeepsTheTaint(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	f := newFixture(t, options{deleting: true, deleteForMove: true, nodeTainted: true, status: infrastructurev1.TinkerbellRemediationStatus{
		Phase:                  infrastructurev1.RemediationPhaseWaiting,
		OutOfServiceTaintAdded: true,
	}})

	f.reconcile(g)

	g.Expect(f.node(g).Spec.Taints).NotTo(BeEmpty(), "the fence stays for the moved remediation")

	err := f.mgmt.Get(context.Background(), types.NamespacedName{Name: machineName, Namespace: ns}, &infrastructurev1.TinkerbellRemediation{})
	g.Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the finalizer is still removed")
}
