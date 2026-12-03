package machine

import (
	"fmt"

	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	rufiov2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell/bmc"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"

	"github.com/tinkerbell/cluster-api-provider-tinkerbell/pkg/bmcjob"
)

// newBMCJob returns a Job in the machine's Tinkerbell namespace that runs operations against
// hw's BMC.
func (scope *machineReconcileScope) newBMCJob(name string, hw *tinkv2.Hardware, operations ...rufiov2.Operations) *rufiov2.Job {
	return bmcjob.New(name, scope.tinkerbellNamespace(), types.NamespacedName{Name: hw.Name, Namespace: hw.Namespace}, operations...)
}

// powerAction returns the bmc operation that runs action.
func powerAction(action rufiov2.PowerAction) rufiov2.Operations {
	return bmcjob.Power(action)
}

// createPowerOffJob creates a BMCJob object with the required tasks for hardware power off.
func (scope *machineReconcileScope) createPowerOffJob(hw *tinkv2.Hardware) error {
	bmcJob := scope.newBMCJob(fmt.Sprintf("%s-poweroff", scope.tinkerbellMachine.Name), hw,
		powerAction(rufiov2.PowerActionHardOff))

	if err := scope.setResourceOwnership(bmcJob); err != nil {
		return fmt.Errorf("setting BMCJob ownership: %w", err)
	}

	if err := scope.tinkerbellClient.Create(scope.ctx, bmcJob); err != nil {
		return fmt.Errorf("creating BMCJob: %w", err)
	}

	scope.log.Info("Created BMCJob to power off hardware",
		"Name", bmcJob.Name,
		"Namespace", bmcJob.Namespace)

	return fmt.Errorf("requeue to wait for job.bmc completion: %s/%s", bmcJob.Namespace, bmcJob.Name)
}

// getJob fetches the Job by name.
func (scope *machineReconcileScope) getJob(name string, job *rufiov2.Job) error {
	namespacedName := types.NamespacedName{
		Name:      name,
		Namespace: scope.tinkerbellNamespace(),
	}

	if err := scope.tinkerbellClient.Get(scope.ctx, namespacedName, job); err != nil {
		return fmt.Errorf("getting BMCJob: %w", err)
	}

	return nil
}

// ensureBMCJobCompletionForDelete ensures the machine power off BMCJob is completed.
// Removes the machint finalizer to let machine delete.
func (scope *machineReconcileScope) ensureBMCJobCompletionForDelete(hardware *tinkv2.Hardware) error {
	// Fetch a poweroff BMCJob for the machine.
	// If Job not found, we remove dependencies and create job.
	bmcJob := &rufiov2.Job{}
	jobName := fmt.Sprintf("%s-poweroff", scope.tinkerbellMachine.Name)

	if err := scope.getJob(jobName, bmcJob); err != nil {
		if apierrors.IsNotFound(err) {
			return scope.createPowerOffJob(hardware)
		}

		return fmt.Errorf("getting BMC job for machine: %w", err)
	}

	// Check the Job conditions to ensure the power off job is complete.
	if rufiov2.HasConditionStatus(bmcJob.Status.Conditions, rufiov2.ConditionTypeCompleted, rufiov2.ConditionStatusTrue) {
		return nil
	}

	if rufiov2.HasConditionStatus(bmcJob.Status.Conditions, rufiov2.ConditionTypeFailed, rufiov2.ConditionStatusTrue) {
		return fmt.Errorf("bmc job %s/%s failed", bmcJob.Namespace, bmcJob.Name)
	}

	return fmt.Errorf("requeue, bmc job %s/%s is not completed", bmcJob.Namespace, bmcJob.Name)
}
