package machine

import (
	"fmt"

	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

const (
	// MachineInstalledImageAnnotation names, on a Cluster API Machine, the operating system
	// image its provisioning installs. The bootstrap provider sets it before the bootstrap
	// data is ready (CABPT does, from a TalosConfig with resetOnDelete).
	MachineInstalledImageAnnotation = "infrastructure.cluster.x-k8s.io/installed-image"

	// MachineReusableImageAnnotation is the bootstrap provider's word, on a Machine being
	// deleted, that the machine's disk was wiped of its configuration and data and still has
	// the named image installed: powered on, it boots that image and fetches its user data
	// anew.
	MachineReusableImageAnnotation = "infrastructure.cluster.x-k8s.io/reusable-image"

	// HardwareReusableImageAnnotation records, on released Hardware, the image a reset left
	// on its disk.
	HardwareReusableImageAnnotation = "hardware.tinkerbell.org/capt-reusable-image"

	// HardwareReusableAddressAnnotation records, with the image, the address the machine had:
	// what the operating system keeps of its network configuration outside the wiped
	// partitions (Talos META) is only right for a machine with the same address.
	HardwareReusableAddressAnnotation = "hardware.tinkerbell.org/capt-reusable-address"

	// provisionedValue is what HardwareProvisionedAnnotation holds on provisioned Hardware.
	provisionedValue = "true"

	installedImageReusedReason    = "InstalledImageReused"
	installedImageNotReusedReason = "InstalledImageNotReused"
)

// reportedAddress is the address the machine's status reports, which setStatus takes from the
// Hardware or the machine's IPAM claim.
func (scope *machineReconcileScope) reportedAddress() string {
	for _, address := range scope.tinkerbellMachine.Status.Addresses {
		if address.Type == corev1.NodeInternalIP {
			return address.Address
		}
	}

	return ""
}

// recordReusableDisk notes on hw, in memory, what the machine being deleted left on its disk:
// the image the bootstrap provider vouched for and the machine's address, or nothing when it
// did not vouch for any.
func (scope *machineReconcileScope) recordReusableDisk(hw *tinkv2.Hardware) {
	delete(hw.Annotations, HardwareReusableImageAnnotation)
	delete(hw.Annotations, HardwareReusableAddressAnnotation)

	if scope.machine == nil {
		return
	}

	image := scope.machine.Annotations[MachineReusableImageAnnotation]
	if image == "" {
		return
	}

	if hw.Annotations == nil {
		hw.Annotations = map[string]string{}
	}

	hw.Annotations[HardwareReusableImageAnnotation] = image
	hw.Annotations[HardwareReusableAddressAnnotation] = scope.reportedAddress()
}

// whyNotReusable returns why hw's disk cannot be powered on for this machine as it is, or ""
// when it can: the previous machine left it wiped, with the image this machine installs, at
// the address this machine has, and the machine is not being provisioned already.
func (scope *machineReconcileScope) whyNotReusable(hw *tinkv2.Hardware) (string, error) {
	if reason := scope.diskMismatch(hw); reason != "" {
		return reason, nil
	}

	// A Workflow means provisioning is under way already.
	if _, err := scope.getWorkflow(); err == nil {
		return "the machine already has a Workflow", nil
	} else if !apierrors.IsNotFound(err) {
		return "", fmt.Errorf("getting Workflow: %w", err)
	}

	return "", nil
}

// diskMismatch compares what hw's record says of its disk with what the machine needs.
func (scope *machineReconcileScope) diskMismatch(hw *tinkv2.Hardware) string {
	image := hw.Annotations[HardwareReusableImageAnnotation]

	wanted := ""
	if scope.machine != nil {
		wanted = scope.machine.Annotations[MachineInstalledImageAnnotation]
	}

	switch {
	case !scope.tinkerbellMachine.Spec.ReuseInstalledImage:
		return "the machine does not set reuseInstalledImage"
	case wanted == "":
		return fmt.Sprintf("the Machine does not name the image it installs (%s)", MachineInstalledImageAnnotation)
	case wanted != image:
		return fmt.Sprintf("it has %s installed and the machine installs %s", image, wanted)
	case hw.Annotations[HardwareReusableAddressAnnotation] != scope.reportedAddress():
		return fmt.Sprintf("it was installed for address %s and the machine has %s",
			hw.Annotations[HardwareReusableAddressAnnotation], scope.reportedAddress())
	case !hasBMC(hw):
		return "it has no BMC to power it on with"
	}

	return ""
}

// reconcileReuse powers hw on in place of provisioning it, when a previous machine left its
// disk installed with what this machine installs. It reports whether it took the machine
// over: false means the machine is to be provisioned with a Workflow, and the record of the
// disk is gone, as the Workflow overwrites what it describes.
func (scope *machineReconcileScope) reconcileReuse(hw *tinkv2.Hardware) (bool, error) {
	if hw.Annotations[HardwareReusableImageAnnotation] == "" {
		return false, nil
	}

	reason, err := scope.whyNotReusable(hw)
	if err != nil {
		return false, err
	}

	if reason == "" {
		done, failed, err := scope.ensurePowerOnJob(hw)
		if err != nil {
			return false, err
		}

		switch {
		case failed:
			reason = "its BMC could not power it on"
		case !done:
			return true, nil
		default:
			return true, scope.markReused(hw)
		}
	}

	if scope.tinkerbellMachine.Spec.ReuseInstalledImage {
		scope.eventf(installedImageNotReusedReason, "Provisioning Hardware %s in full: %s", hw.Name, reason)
	}

	return false, scope.forgetReusableDisk(hw)
}

// ensurePowerOnJob creates the bmc Job that powers hw on, and reports its outcome.
func (scope *machineReconcileScope) ensurePowerOnJob(hw *tinkv2.Hardware) (done, failed bool, _ error) {
	name := scope.tinkerbellMachine.Name + "-poweron"
	job := &rufiov2.Job{}

	err := scope.getJob(name, job)
	if apierrors.IsNotFound(err) {
		job = scope.newBMCJob(name, hw, powerOperation(rufiov2.PowerOperationOn))

		if err := scope.setResourceOwnership(job); err != nil {
			return false, false, fmt.Errorf("setting BMCJob ownership: %w", err)
		}

		if err := scope.tinkerbellClient.Create(scope.ctx, job); err != nil {
			return false, false, fmt.Errorf("creating BMCJob: %w", err)
		}

		scope.log.Info("Created BMCJob to power on hardware with a reusable disk", "Name", job.Name, "Namespace", job.Namespace)

		return false, false, nil
	}

	if err != nil {
		return false, false, err
	}

	done = rufiov2.HasConditionStatus(job.Status.Conditions, rufiov2.ConditionTypeCompleted, rufiov2.ConditionStatusTrue)
	failed = rufiov2.HasConditionStatus(job.Status.Conditions, rufiov2.ConditionTypeFailed, rufiov2.ConditionStatusTrue)

	return done, failed, nil
}

// markReused makes the machine ready on a disk that was powered on rather than written.
func (scope *machineReconcileScope) markReused(hw *tinkv2.Hardware) error {
	image := hw.Annotations[HardwareReusableImageAnnotation]
	base := hw.DeepCopy()

	delete(hw.Annotations, HardwareReusableImageAnnotation)
	delete(hw.Annotations, HardwareReusableAddressAnnotation)
	hw.Annotations[HardwareProvisionedAnnotation] = provisionedValue

	if err := scope.tinkerbellClient.Patch(scope.ctx, hw, client.MergeFrom(base)); err != nil {
		return fmt.Errorf("patching Hardware: %w", err)
	}

	scope.eventf(installedImageReusedReason, "Powered on Hardware %s with %s already installed; no Workflow was run", hw.Name, image)
	scope.log.Info("Marking TinkerbellMachine as Ready", "reusedImage", image)

	scope.tinkerbellMachine.Status.Ready = true
	scope.tinkerbellMachine.Status.Initialization = &infrastructurev1.TinkerbellMachineInitializationStatus{
		Provisioned: new(true),
	}

	return nil
}

func (scope *machineReconcileScope) forgetReusableDisk(hw *tinkv2.Hardware) error {
	base := hw.DeepCopy()

	delete(hw.Annotations, HardwareReusableImageAnnotation)
	delete(hw.Annotations, HardwareReusableAddressAnnotation)

	if err := scope.tinkerbellClient.Patch(scope.ctx, hw, client.MergeFrom(base)); err != nil {
		return fmt.Errorf("patching Hardware: %w", err)
	}

	return nil
}
