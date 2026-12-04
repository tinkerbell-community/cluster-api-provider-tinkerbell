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
	"fmt"

	tinkv2 "github.com/tinkerbell/tinkerbell/api/v1alpha2/tinkerbell"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/metrics"
)

// DefaultMaxProvisioningAttempts is how many Workflows CAPT creates to provision a machine
// before it gives up, when --max-provisioning-attempts is not set. Each attempt re-images the
// machine from scratch.
const DefaultMaxProvisioningAttempts = 3

// provisioningAttemptLimit is the configured attempt limit, or the default.
func (scope *machineReconcileScope) provisioningAttemptLimit() int32 {
	if scope.maxProvisioningAttempts < 1 {
		return DefaultMaxProvisioningAttempts
	}

	return int32(min(scope.maxProvisioningAttempts, int(^uint32(0)>>1))) //nolint:gosec // bounded above
}

// retryProvisioning handles a Workflow that failed or timed out before the machine was ever
// provisioned. While attempts remain, the Workflow and what CAPT created for it are removed so
// that the next reconcile creates a fresh one, which boots the machine into the installer again.
// Once they are used up, the last Workflow is kept for inspection and the machine is left for a
// MachineHealthCheck or an operator. Neither case is a reconcile error: the condition says what
// happened.
//
// A Workflow whose actions all succeeded and that failed afterwards, in a post step such as
// ejecting an ISO, is not retried: the machine is installed and may already have joined.
// previousReason is the Provisioned condition's reason before this reconcile, so that what is
// reported once is not reported again.
func (scope *machineReconcileScope) retryProvisioning(wf *tinkv2.Workflow, previousReason string) error {
	if actionsSucceeded(wf) {
		return scope.haltAfterActionsSucceeded(wf, previousReason)
	}

	limit := scope.provisioningAttemptLimit()
	// A machine created by an earlier CAPT has no count; its Workflow is its first attempt.
	attempts := max(scope.tinkerbellMachine.Status.ProvisioningAttempts, 1)

	outcome, reason, result := "failed", infrastructurev1.WorkflowFailedReason, metrics.ResultFailed
	if wf.Status.Metadata.Workflow.State == tinkv2.StateTimeout {
		outcome, reason, result = "timed out", infrastructurev1.WorkflowTimedOutReason, metrics.ResultTimedOut
	}

	detail := workflowStatusMessage(wf)

	if attempts >= limit {
		scope.setCondition(infrastructurev1.ProvisionedCondition, metav1.ConditionFalse,
			infrastructurev1.ProvisioningRetryLimitReachedReason,
			fmt.Sprintf("all %d provisioning attempts failed; Workflow %s/%s %s and is kept for inspection: %s",
				limit, wf.Namespace, wf.Name, outcome, detail))

		if err := scope.countWorkflow(wf, result); err != nil {
			return err
		}

		if previousReason != infrastructurev1.ProvisioningRetryLimitReachedReason {
			scope.warnf(infrastructurev1.ProvisioningRetryLimitReachedReason,
				"Workflow %s/%s %s on the last of %d attempts, giving up: %s", wf.Namespace, wf.Name, outcome, limit, detail)
		}

		return nil
	}

	scope.setCondition(infrastructurev1.ProvisionedCondition, metav1.ConditionFalse, reason,
		fmt.Sprintf("attempt %d of %d %s, retrying: %s", attempts, limit, outcome, detail))
	scope.warnf(reason, "Workflow %s/%s %s (attempt %d of %d), recreating it: %s",
		wf.Namespace, wf.Name, outcome, attempts, limit, detail)

	counted, err := scope.countOnce(wf)
	if err != nil {
		return err
	}

	if counted {
		metrics.Workflows.WithLabelValues(result).Inc()
		metrics.ProvisioningRetries.Inc()
	}

	// The next attempt counts from here, also for a machine an earlier CAPT left uncounted.
	scope.tinkerbellMachine.Status.ProvisioningAttempts = attempts

	if err := scope.removeDependencies(); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("removing the failed Workflow: %w", err)
	}

	return nil
}

// haltAfterActionsSucceeded reports a Workflow that failed after every action succeeded, and
// leaves it for an operator: CAPT neither retries it nor marks the machine provisioned.
func (scope *machineReconcileScope) haltAfterActionsSucceeded(wf *tinkv2.Workflow, previousReason string) error {
	scope.setCondition(infrastructurev1.ProvisionedCondition, metav1.ConditionFalse, infrastructurev1.WorkflowFailedReason,
		fmt.Sprintf("Workflow %s/%s failed after its actions succeeded, in a step after them; it is not retried because the machine "+
			"may already be installed. Inspect the Workflow, then delete the Machine or mark the Hardware %s=true: %s",
			wf.Namespace, wf.Name, HardwareProvisionedAnnotation, workflowStatusMessage(wf)))

	if err := scope.countWorkflow(wf, metrics.ResultFailed); err != nil {
		return err
	}

	if previousReason != infrastructurev1.WorkflowFailedReason {
		scope.warnf(infrastructurev1.WorkflowFailedReason,
			"Workflow %s/%s failed after its actions succeeded; not retried, the machine may already be installed", wf.Namespace, wf.Name)
	}

	return nil
}

// actionsSucceeded reports whether every action of wf succeeded, so that its failure came after
// them. Without rendered tasks it goes by the current action.
func actionsSucceeded(wf *tinkv2.Workflow) bool {
	actions := 0

	for _, task := range wf.Status.RenderedTasks {
		for _, action := range task.Actions {
			if action.Metadata.State != tinkv2.StateSuccess {
				return false
			}

			actions++
		}
	}

	if actions > 0 {
		return true
	}

	return wf.Status.Metadata.Action.State == tinkv2.StateSuccess
}
