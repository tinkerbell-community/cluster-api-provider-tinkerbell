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

package machine

import (
	"errors"
	"fmt"

	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/metrics"
)

const (
	// DeprovisionResultAnnotation records on a deleting TinkerbellMachine how its deprovision
	// ended (succeeded, failed or skipped), so that it runs once, however often deletion is
	// reconciled afterwards.
	DeprovisionResultAnnotation = "capt.tinkerbell.org/deprovision-result"

	deprovisionSucceeded = "succeeded"
	deprovisionFailed    = "failed"
	deprovisionSkipped   = "skipped"

	// deprovisionTaskPrefix goes between the machine's name and an inline deprovision entry's
	// name, so its Tasks never collide with the provisioning ones.
	deprovisionTaskPrefix = "deprovision-"

	deprovisionOrigin = "deprovision"
)

// deprovisionWorkflowName is the name of the machine's deprovision Workflow.
func (scope *machineReconcileScope) deprovisionWorkflowName() string {
	return scope.tinkerbellMachine.Name + "-deprovision"
}

// deprovisionTaskNames returns the names of the Tasks CAPT creates for the machine's inline
// deprovision entries, or nil when the machine has none.
func (scope *machineReconcileScope) deprovisionTaskNames() map[string]bool {
	d := scope.tinkerbellMachine.Spec.Deprovision
	if d == nil {
		return nil
	}

	names := map[string]bool{}

	for _, task := range d.Tasks {
		if task.TaskInline != nil {
			names[scope.inlineTask(task, deprovisionTaskPrefix).Name] = true
		}
	}

	return names
}

// reconcileDeprovision runs the machine's deprovision Tasks on hw before it is powered off and
// released, and reports whether deletion may go on. A deprovision that fails or times out does
// not hold deletion up: the Hardware is quarantined instead (see
// HardwareDeprovisionFailedAnnotation).
func (scope *machineReconcileScope) reconcileDeprovision(hw *tinkv2.Hardware) (bool, error) {
	d := scope.tinkerbellMachine.Spec.Deprovision
	if d == nil {
		return true, nil
	}

	if _, decided := scope.tinkerbellMachine.Annotations[DeprovisionResultAnnotation]; decided {
		return true, nil
	}

	if hw.Annotations[HardwareProvisionedAnnotation] != "true" {
		return scope.skipDeprovision(hw, "the machine was never provisioned")
	}

	if !hasBMC(hw) {
		return scope.skipDeprovision(hw, "the Hardware has no BMC to boot it into the installer environment")
	}

	wf := &tinkv2.Workflow{}
	err := scope.tinkerbellClient.Get(scope.ctx, types.NamespacedName{Namespace: scope.tinkerbellNamespace(), Name: scope.deprovisionWorkflowName()}, wf)

	switch {
	case apierrors.IsNotFound(err):
		return scope.startDeprovision(hw, d)
	case err != nil:
		return false, fmt.Errorf("getting the deprovision Workflow: %w", err)
	}

	return scope.followDeprovision(hw, wf)
}

// followDeprovision acts on the state of the deprovision Workflow wf.
func (scope *machineReconcileScope) followDeprovision(hw *tinkv2.Hardware, wf *tinkv2.Workflow) (bool, error) {
	switch wf.Status.Metadata.Workflow.State {
	case tinkv2.StateSuccess:
		scope.eventf("DeprovisionSucceeded", "deprovision Workflow %s/%s succeeded on Hardware %s/%s", wf.Namespace, wf.Name, hw.Namespace, hw.Name)
		metrics.Deprovisions.WithLabelValues(metrics.ResultSucceeded).Inc()
		scope.recordDeprovision(deprovisionSucceeded)

		return true, scope.removeDeprovisionWorkflow()
	case tinkv2.StateFailed:
		return scope.failDeprovision(hw, fmt.Sprintf("deprovision Workflow %s/%s failed: %s", wf.Namespace, wf.Name, workflowStatusMessage(wf)))
	case tinkv2.StateTimeout:
		return scope.failDeprovision(hw, fmt.Sprintf("deprovision Workflow %s/%s timed out: %s", wf.Namespace, wf.Name, workflowStatusMessage(wf)))
	default:
		scope.setDeleting(infrastructurev1.DeprovisioningHardwareReason, workflowStatusMessage(wf))

		return false, nil
	}
}

// startDeprovision clears the Hardware's user data, which the machine does not need again, and
// creates the deprovision Workflow. A deprovision that cannot be created because of how it is
// written, such as a Task that does not exist, fails like one that ran and failed.
func (scope *machineReconcileScope) startDeprovision(hw *tinkv2.Hardware, d *infrastructurev1.Deprovision) (bool, error) {
	if err := scope.clearHardwareUserData(hw); err != nil {
		return false, err
	}

	err := scope.createTaskWorkflow(hw, d.Tasks, deprovisionOrigin, workflowOptions{
		name:           scope.deprovisionWorkflowName(),
		taskPrefix:     deprovisionTaskPrefix,
		timeoutSeconds: int64(d.TimeoutSeconds),
	})

	switch {
	case errors.Is(err, ErrHardwareMissingDiskConfiguration), errors.Is(err, ErrTaskNotFound), errors.Is(err, ErrTaskConflict),
		errors.Is(err, ErrTaskManagedByCAPT), errors.Is(err, ErrTemplatedCustombootConfig):
		return scope.failDeprovision(hw, fmt.Sprintf("the deprovision Workflow cannot be created: %v", err))
	case err != nil:
		return false, fmt.Errorf("creating the deprovision Workflow: %w", err)
	}

	scope.setDeleting(infrastructurev1.DeprovisioningHardwareReason, "the deprovision Workflow was created")

	return false, nil
}

// failDeprovision quarantines hw, so that no machine selects it until an operator has looked at
// it, and lets deletion go on.
func (scope *machineReconcileScope) failDeprovision(hw *tinkv2.Hardware, message string) (bool, error) {
	if err := scope.patchHardwareAnnotations(hw, map[string]string{HardwareDeprovisionFailedAnnotation: message}); err != nil {
		return false, fmt.Errorf("quarantining Hardware %s/%s: %w", hw.Namespace, hw.Name, err)
	}

	scope.warnf("DeprovisionFailed", "%s; Hardware %s/%s is not selected again until the %s annotation is removed",
		message, hw.Namespace, hw.Name, HardwareDeprovisionFailedAnnotation)
	metrics.Deprovisions.WithLabelValues(metrics.ResultFailed).Inc()
	scope.recordDeprovision(deprovisionFailed)

	return true, scope.removeDeprovisionWorkflow()
}

// skipDeprovision lets deletion go on without deprovisioning, and says why.
func (scope *machineReconcileScope) skipDeprovision(hw *tinkv2.Hardware, why string) (bool, error) {
	scope.warnf("DeprovisionSkipped", "the deprovision Tasks are not run on Hardware %s/%s: %s", hw.Namespace, hw.Name, why)
	metrics.Deprovisions.WithLabelValues(metrics.ResultSkipped).Inc()
	scope.recordDeprovision(deprovisionSkipped)

	return true, nil
}

// recordDeprovision records how the deprovision ended; the deferred patch of the deletion writes it.
func (scope *machineReconcileScope) recordDeprovision(result string) {
	if scope.tinkerbellMachine.Annotations == nil {
		scope.tinkerbellMachine.Annotations = map[string]string{}
	}

	scope.tinkerbellMachine.Annotations[DeprovisionResultAnnotation] = result
}

// removeDeprovisionWorkflow removes the deprovision Workflow and the machine's Tasks.
func (scope *machineReconcileScope) removeDeprovisionWorkflow() error {
	wf := &tinkv2.Workflow{}

	err := scope.tinkerbellClient.Get(scope.ctx, types.NamespacedName{Namespace: scope.tinkerbellNamespace(), Name: scope.deprovisionWorkflowName()}, wf)

	switch {
	case apierrors.IsNotFound(err):
	case err != nil:
		return fmt.Errorf("getting the deprovision Workflow: %w", err)
	default:
		if err := scope.tinkerbellClient.Delete(scope.ctx, wf); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("removing the deprovision Workflow: %w", err)
		}
	}

	return scope.removeTasks(nil)
}

// clearHardwareUserData removes the machine's user data from hw.
func (scope *machineReconcileScope) clearHardwareUserData(hw *tinkv2.Hardware) error {
	if hardwareUserData(hw) == nil {
		return nil
	}

	base := hw.DeepCopy()
	hw.Spec.Instance.Userdata = nil

	if err := scope.tinkerbellClient.Patch(scope.ctx, hw, client.MergeFrom(base)); err != nil {
		return fmt.Errorf("clearing the Hardware's user data: %w", err)
	}

	return nil
}
