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
	"strings"
	"time"

	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/util/conditions"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/metrics"
)

// setCondition records a condition on the TinkerbellMachine. It is written by the next patch.
func (scope *machineReconcileScope) setCondition(conditionType string, status metav1.ConditionStatus, reason, message string) {
	conditions.Set(scope.tinkerbellMachine, metav1.Condition{
		Type:               conditionType,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: scope.tinkerbellMachine.Generation,
	})
}

// setReadySummary sets the Ready condition from the conditions that describe provisioning.
// Cluster API mirrors it into the Machine's InfrastructureReady condition. IPAddressClaimed is
// only present when the machine claims an address from a pool.
func (scope *machineReconcileScope) setReadySummary() {
	if err := conditions.SetSummaryCondition(scope.tinkerbellMachine, scope.tinkerbellMachine, clusterv1.ReadyCondition,
		conditions.ForConditionTypes{
			infrastructurev1.HardwareSelectedCondition,
			infrastructurev1.IPAddressClaimedCondition,
			infrastructurev1.ProvisionedCondition,
		},
		conditions.IgnoreTypesIfMissing{infrastructurev1.IPAddressClaimedCondition},
	); err != nil {
		scope.log.Error(err, "computing the Ready condition")
	}
}

// reportHardwareSelection records the outcome of ensureHardware.
func (scope *machineReconcileScope) reportHardwareSelection(err error) {
	switch {
	case err == nil:
		scope.setCondition(infrastructurev1.HardwareSelectedCondition, metav1.ConditionTrue,
			infrastructurev1.HardwareSelectedReason, "")
	case errors.Is(err, errHardwareClaimRequeue):
		scope.setCondition(infrastructurev1.HardwareSelectedCondition, metav1.ConditionFalse,
			infrastructurev1.HardwareClaimConflictReason, "another machine claimed the chosen Hardware first")
	case errors.Is(err, ErrNoHardwareAvailable):
		scope.setCondition(infrastructurev1.HardwareSelectedCondition, metav1.ConditionFalse,
			infrastructurev1.NoHardwareAvailableReason, scope.noHardwareMessage())
	}
}

// noHardwareMessage says what selection looked for when it found nothing.
func (scope *machineReconcileScope) noHardwareMessage() string {
	if domain := scope.failureDomain(); domain != "" {
		return fmt.Sprintf("no unclaimed Hardware in failure domain %q (label %s) matches the machine's hardwareAffinity",
			domain, FailureDomainLabel)
	}

	return "no unclaimed Hardware matches the machine's hardwareAffinity"
}

// workflowStatusMessage describes where wf is: its current task and action, and the action's
// message, such as why it failed.
func workflowStatusMessage(wf *tinkv2.Workflow) string {
	meta := wf.Status.Metadata

	var parts []string

	if meta.Task.Name != "" {
		parts = append(parts, fmt.Sprintf("task %q", meta.Task.Name))
	}

	if meta.Action.Name != "" {
		parts = append(parts, fmt.Sprintf("action %q", meta.Action.Name))
	}

	msg := strings.Join(parts, ", ")

	if meta.Action.Message != "" {
		if msg != "" {
			msg += ": "
		}

		msg += meta.Action.Message
	}

	return msg
}

// reportWorkflow records the Provisioned condition for the Workflow's state.
func (scope *machineReconcileScope) reportWorkflow(wf *tinkv2.Workflow) {
	msg := workflowStatusMessage(wf)

	switch wf.Status.Metadata.Workflow.State {
	case tinkv2.StateSuccess:
		scope.setProvisioned()
	case tinkv2.StateFailed:
		scope.setCondition(infrastructurev1.ProvisionedCondition, metav1.ConditionFalse,
			infrastructurev1.WorkflowFailedReason, msg)
	case tinkv2.StateTimeout:
		scope.setCondition(infrastructurev1.ProvisionedCondition, metav1.ConditionFalse,
			infrastructurev1.WorkflowTimedOutReason, msg)
	case tinkv2.StateRunning, tinkv2.StatePost:
		scope.setCondition(infrastructurev1.ProvisionedCondition, metav1.ConditionFalse,
			infrastructurev1.WorkflowRunningReason, msg)
	default:
		scope.setCondition(infrastructurev1.ProvisionedCondition, metav1.ConditionFalse,
			infrastructurev1.WaitingForWorkflowReason, msg)
	}
}

// setProvisioned records that the machine is installed.
func (scope *machineReconcileScope) setProvisioned() {
	scope.setCondition(infrastructurev1.ProvisionedCondition, metav1.ConditionTrue, infrastructurev1.ProvisionedReason, "")
}

// observeProvisioned counts the succeeded provisioning Workflow wf, once, and observes how long it
// took from the Hardware claim, which the HardwareSelected condition's transition time records.
func (scope *machineReconcileScope) observeProvisioned(wf *tinkv2.Workflow) error {
	counted, err := scope.countOnce(wf)
	if err != nil || !counted {
		return err
	}

	metrics.Workflows.WithLabelValues(metrics.ResultSucceeded).Inc()

	if selected := conditions.Get(scope.tinkerbellMachine, infrastructurev1.HardwareSelectedCondition); selected != nil &&
		selected.Status == metav1.ConditionTrue && !selected.LastTransitionTime.IsZero() {
		metrics.ProvisioningDuration.Observe(time.Since(selected.LastTransitionTime.Time).Seconds())
	}

	return nil
}

// setDeleting records the step deletion is at.
func (scope *machineReconcileScope) setDeleting(reason, message string) {
	scope.setCondition(infrastructurev1.DeletingCondition, metav1.ConditionTrue, reason, message)
}
