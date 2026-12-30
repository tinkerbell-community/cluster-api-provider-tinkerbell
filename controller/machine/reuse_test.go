package machine //nolint:testpackage

import (
	"testing"

	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	reuseImage   = "factory.talos.dev/metal-installer/abc:v1.14.4"
	reuseAddress = "10.0.0.11"
)

// reuseTestScope returns the scope of a new machine that asks to reuse an installed image,
// installs reuseImage and was given reuseAddress, and the Hardware it claimed as stored.
func reuseTestScope(g Gomega, hw *tinkv2.Hardware, objects ...client.Object) (*machineReconcileScope, *tinkv2.Hardware) {
	scope := workflowTestScope(g, append([]client.Object{hw}, objects...)...)
	scope.tinkerbellMachine.Spec.Tasks = talosTasks()
	scope.tinkerbellMachine.Spec.ReuseInstalledImage = true
	scope.tinkerbellMachine.Status.Addresses = []corev1.NodeAddress{{Type: corev1.NodeInternalIP, Address: reuseAddress}}
	scope.machine.Annotations = map[string]string{MachineInstalledImageAnnotation: reuseImage}

	stored := &tinkv2.Hardware{}
	g.Expect(scope.tinkerbellClient.Get(scope.ctx, client.ObjectKeyFromObject(hw), stored)).To(Succeed())

	return scope, stored
}

// reusableHardware is Hardware a previous machine left installed with image at address.
func reusableHardware(withBMC bool, image, address string) *tinkv2.Hardware {
	hw := workflowTestHardware(withBMC)
	hw.Annotations = map[string]string{
		HardwareReusableImageAnnotation:   image,
		HardwareReusableAddressAnnotation: address,
	}

	return hw
}

func powerOnJobKey() types.NamespacedName {
	return types.NamespacedName{Name: wfMachine + "-poweron", Namespace: wfNamespace}
}

func getHardware(g Gomega, scope *machineReconcileScope) *tinkv2.Hardware {
	hw := &tinkv2.Hardware{}
	g.Expect(scope.tinkerbellClient.Get(scope.ctx, types.NamespacedName{Name: wfHardware, Namespace: wfNamespace}, hw)).To(Succeed())

	return hw
}

func expectNoWorkflow(g Gomega, scope *machineReconcileScope) {
	err := scope.tinkerbellClient.Get(scope.ctx, machineKey(), &tinkv2.Workflow{})
	g.Expect(apierrors.IsNotFound(err)).To(BeTrue(), "Expected no Workflow, got %v", err)
}

func expectNoPowerOnJob(g Gomega, scope *machineReconcileScope) {
	err := scope.tinkerbellClient.Get(scope.ctx, powerOnJobKey(), &rufiov2.Job{})
	g.Expect(apierrors.IsNotFound(err)).To(BeTrue(), "Expected no power on Job, got %v", err)
}

// Hardware that still has the image the machine installs is powered on, not provisioned: no
// Workflow is created, and the machine is ready once the BMC has powered it on.
func Test_reconcile_powers_on_hardware_that_has_the_image(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	scope, hw := reuseTestScope(g, reusableHardware(true, reuseImage, reuseAddress))

	g.Expect(scope.reconcile(hw)).To(Succeed())
	g.Expect(scope.tinkerbellMachine.Status.Ready).To(BeFalse())
	expectNoWorkflow(g, scope)

	job := &rufiov2.Job{}
	g.Expect(scope.tinkerbellClient.Get(scope.ctx, powerOnJobKey(), job)).To(Succeed())
	g.Expect(job.Spec).To(Equal(rufiov2.JobSpec{
		HardwareRef: &rufiov2.SimpleReference{Name: wfHardware},
		Operations:  []rufiov2.Operation{powerOperation(rufiov2.PowerOperationOn)},
	}))
	expectOwnedByMachine(g, scope, job)

	// Still running: nothing changes.
	g.Expect(scope.reconcile(getHardware(g, scope))).To(Succeed())
	g.Expect(scope.tinkerbellMachine.Status.Ready).To(BeFalse())
	expectNoWorkflow(g, scope)

	job.Status.Conditions = []rufiov2.Condition{{Type: rufiov2.ConditionTypeCompleted, Status: rufiov2.ConditionStatusTrue}}
	g.Expect(scope.tinkerbellClient.Update(scope.ctx, job)).To(Succeed())

	g.Expect(scope.reconcile(getHardware(g, scope))).To(Succeed())
	g.Expect(scope.tinkerbellMachine.Status.Ready).To(BeTrue())
	expectNoWorkflow(g, scope)

	persisted := getHardware(g, scope)
	g.Expect(persisted.Annotations).To(HaveKeyWithValue(HardwareProvisionedAnnotation, "true"))
	g.Expect(persisted.Annotations).NotTo(HaveKey(HardwareReusableImageAnnotation), "the record is used up")
	g.Expect(persisted.Annotations).NotTo(HaveKey(HardwareReusableAddressAnnotation))
}

// Anything that makes the disk not what this machine would install, or not reachable the way
// this machine will be, means a full provisioning; the record is dropped with it, as the
// Workflow is about to overwrite what it describes.
func Test_reconcile_provisions_when_the_disk_cannot_be_reused(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		hw     *tinkv2.Hardware
		mutate func(*machineReconcileScope)
	}{
		"nothing_recorded":       {hw: workflowTestHardware(true)},
		"another_image":          {hw: reusableHardware(true, "factory.talos.dev/metal-installer/abc:v1.14.3", reuseAddress)},
		"another_address":        {hw: reusableHardware(true, reuseImage, "10.0.0.99")},
		"no_bmc_to_power_it_on":  {hw: reusableHardware(false, reuseImage, reuseAddress)},
		"machine_did_not_opt_in": {hw: reusableHardware(true, reuseImage, reuseAddress), mutate: func(s *machineReconcileScope) { s.tinkerbellMachine.Spec.ReuseInstalledImage = false }},
		"machine_names_no_image": {hw: reusableHardware(true, reuseImage, reuseAddress), mutate: func(s *machineReconcileScope) { s.machine.Annotations = nil }},
		"no_machine":             {hw: reusableHardware(true, reuseImage, reuseAddress), mutate: func(s *machineReconcileScope) { s.machine = nil }},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			scope, hw := reuseTestScope(g, tc.hw)
			if tc.mutate != nil {
				tc.mutate(scope)
			}

			g.Expect(scope.reconcile(hw)).To(Succeed())

			getWorkflow(g, scope)
			expectNoPowerOnJob(g, scope)

			persisted := getHardware(g, scope)
			g.Expect(persisted.Annotations).NotTo(HaveKey(HardwareReusableImageAnnotation))
			g.Expect(persisted.Annotations).NotTo(HaveKey(HardwareReusableAddressAnnotation))
		})
	}
}

// A BMC that cannot power the machine on must not strand it: it is provisioned in full.
func Test_reconcile_provisions_when_the_power_on_fails(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	job := &rufiov2.Job{
		ObjectMeta: metav1.ObjectMeta{Name: powerOnJobKey().Name, Namespace: wfNamespace},
		Status: rufiov2.JobStatus{Conditions: []rufiov2.Condition{
			{Type: rufiov2.ConditionTypeFailed, Status: rufiov2.ConditionStatusTrue},
		}},
	}
	scope, hw := reuseTestScope(g, reusableHardware(true, reuseImage, reuseAddress), job)

	g.Expect(scope.reconcile(hw)).To(Succeed())

	getWorkflow(g, scope)
	g.Expect(getHardware(g, scope).Annotations).NotTo(HaveKey(HardwareReusableImageAnnotation))
	g.Expect(scope.tinkerbellMachine.Status.Ready).To(BeFalse())
}

// A machine already being provisioned by a Workflow stays on that path.
func Test_reconcile_does_not_reuse_once_a_workflow_exists(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	wf := &tinkv2.Workflow{ObjectMeta: metav1.ObjectMeta{Name: wfMachine, Namespace: wfNamespace}}
	scope, hw := reuseTestScope(g, reusableHardware(true, reuseImage, reuseAddress), wf)

	g.Expect(scope.reconcile(hw)).To(Succeed())

	expectNoPowerOnJob(g, scope)
}

// Releasing Hardware records what a reset left on its disk, and only then: without the
// bootstrap provider's word that the disk was wiped, nothing is known about it.
func Test_releaseHardware_records_a_reusable_disk(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		machineAnnotations map[string]string
		noMachine          bool
		wantImage          string
	}{
		"reset":         {machineAnnotations: map[string]string{MachineReusableImageAnnotation: reuseImage}, wantImage: reuseImage},
		"not_reset":     {machineAnnotations: map[string]string{MachineInstalledImageAnnotation: reuseImage}},
		"no_machine":    {noMachine: true},
		"no_annotation": {},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			// A record from an earlier machine must not outlive this one.
			hw := reusableHardware(true, "stale", "10.9.9.9")
			hw.Annotations[HardwareProvisionedAnnotation] = "true"

			scope, stored := reuseTestScope(g, hw)
			scope.machine.Annotations = tc.machineAnnotations

			if tc.noMachine {
				scope.machine = nil
			}

			g.Expect(scope.releaseHardware(stored)).To(Succeed())

			persisted := getHardware(g, scope)
			g.Expect(persisted.Annotations).NotTo(HaveKey(HardwareProvisionedAnnotation))

			if tc.wantImage == "" {
				g.Expect(persisted.Annotations).NotTo(HaveKey(HardwareReusableImageAnnotation))
				g.Expect(persisted.Annotations).NotTo(HaveKey(HardwareReusableAddressAnnotation))

				return
			}

			g.Expect(persisted.Annotations).To(HaveKeyWithValue(HardwareReusableImageAnnotation, tc.wantImage))
			g.Expect(persisted.Annotations).To(HaveKeyWithValue(HardwareReusableAddressAnnotation, reuseAddress))
		})
	}
}
