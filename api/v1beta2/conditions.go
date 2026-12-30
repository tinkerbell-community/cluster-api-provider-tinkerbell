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

package v1beta2

// TinkerbellMachine condition types and reasons.
const (
	// IPAddressClaimedCondition reports whether the address requested through
	// spec.addressFromPool has been allocated and written to the selected Hardware.
	// It is absent when no pool is configured.
	IPAddressClaimedCondition = "IPAddressClaimed"

	// IPAddressClaimedReason means the address is allocated and reserved on the Hardware.
	IPAddressClaimedReason = "IPAddressClaimed"

	// WaitingForIPAddressReason means the IPAddressClaim exists but the IPAM provider has not
	// bound an address to it yet.
	WaitingForIPAddressReason = "WaitingForIPAddress"

	// IPAddressClaimDeletingReason means the IPAddressClaim has a deletion timestamp. CAPT does
	// not recreate it, because the machine may be running on the address being released.
	IPAddressClaimDeletingReason = "IPAddressClaimDeleting"

	// IPAddressClaimInvalidReason means the claim or its address cannot be applied to the
	// Hardware; the condition message says why.
	IPAddressClaimInvalidReason = "IPAddressClaimInvalid"
)

// TinkerbellMachine conditions reporting hardware selection, provisioning and deletion.
const (
	// HardwareSelectedCondition reports whether a Hardware has been claimed for the machine.
	HardwareSelectedCondition = "HardwareSelected"

	// HardwareSelectedReason means a Hardware is claimed for the machine.
	HardwareSelectedReason = "HardwareSelected"

	// NoHardwareAvailableReason means no unclaimed Hardware matches the machine's affinity and
	// failure domain; the condition message says what was looked for.
	NoHardwareAvailableReason = "NoHardwareAvailable"

	// HardwareClaimConflictReason means another machine claimed the chosen Hardware first; the
	// next reconcile picks another.
	HardwareClaimConflictReason = "HardwareClaimConflict"

	// ProvisionedCondition reports whether the machine's Workflow installed it.
	ProvisionedCondition = "Provisioned"

	// ProvisionedReason means the Workflow succeeded, now or before.
	ProvisionedReason = "Provisioned"

	// WorkflowNotCreatedReason means CAPT could not create the Workflow; the message says why, for
	// example that neither the machine, its Hardware nor the cluster names tasks.
	WorkflowNotCreatedReason = "WorkflowNotCreated"

	// WaitingForWorkflowReason means the Workflow exists but has not started.
	WaitingForWorkflowReason = "WaitingForWorkflow"

	// WorkflowRunningReason means the Workflow is running; the message names the task and action.
	WorkflowRunningReason = "WorkflowRunning"

	// WorkflowNotRenderedReason means Tinkerbell cannot render the Workflow; the message says why.
	WorkflowNotRenderedReason = "WorkflowNotRendered"

	// WorkflowFailedReason means the Workflow failed; the message names the failed action.
	WorkflowFailedReason = "WorkflowFailed"

	// WorkflowTimedOutReason means the Workflow ran out of time.
	WorkflowTimedOutReason = "WorkflowTimedOut"

	// ProvisioningRetryLimitReachedReason means every provisioning attempt failed and CAPT stopped
	// recreating the Workflow, which is kept for inspection.
	ProvisioningRetryLimitReachedReason = "ProvisioningRetryLimitReached"

	// DeletingCondition reports the progress of deleting the machine.
	DeletingCondition = "Deleting"

	// DeprovisioningHardwareReason means the deprovision Workflow is running on the Hardware.
	DeprovisioningHardwareReason = "DeprovisioningHardware"

	// PoweringOffHardwareReason means the Hardware is being powered off through its BMC.
	PoweringOffHardwareReason = "PoweringOffHardware"

	// ReleasingHardwareReason means the Hardware and the machine's IP address are being released.
	ReleasingHardwareReason = "ReleasingHardware"
)
