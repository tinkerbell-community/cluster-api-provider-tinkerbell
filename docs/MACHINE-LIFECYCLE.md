# Machine lifecycle: conditions, retries, quarantine and metrics

## Conditions

Every TinkerbellMachine reports where it is:

| Condition | True when | False reasons |
| --- | --- | --- |
| `HardwareSelected` | a Hardware is claimed | `NoHardwareAvailable` (the message names the failure domain, when there is one), `HardwareClaimConflict` (another machine was faster; retried at once) |
| `IPAddressClaimed` | the address from `addressFromPool` is on the Hardware | see [IPAM](IPAM.md) |
| `Provisioned` | the Workflow succeeded | `WorkflowNotCreated` (the message says why, for example `no tasks found`), `WaitingForWorkflow`, `WorkflowRunning`, `WorkflowNotRendered`, `WorkflowFailed`, `WorkflowTimedOut`, `ProvisioningRetryLimitReached` |
| `Deleting` | set while the machine is deleted | `DeprovisioningHardware`, `PoweringOffHardware`, `ReleasingHardware` |
| `Ready` | summary of the first three | the reason of the condition holding it back |

`Provisioned` names the Workflow's current task and action, and the action's message when it fails, so
`kubectl get tinkerbellmachine -o yaml` usually says why a machine is not coming up. Cluster API mirrors
`Ready` into the Machine's `InfrastructureReady` condition.

## Retrying a failed provisioning

A Workflow that fails or times out before the machine was ever provisioned is removed and created again,
which boots the machine into the installer again. The manager flag `--max-provisioning-attempts` (default
3) bounds how many Workflows are created; `status.provisioningAttempts` counts them. When the attempts are
used up, `Provisioned` is `False` with reason `ProvisioningRetryLimitReached`, the last Workflow is kept for
inspection, and the machine waits for a MachineHealthCheck or an operator to delete it.

A machine that was provisioned once is never re-provisioned by CAPT.

## Hardware that is not selected

Hardware carrying either annotation is left out when a machine looks for Hardware. A machine that already
holds the Hardware keeps it.

| Annotation | Set by | Means |
| --- | --- | --- |
| `tinkerbell.org/disabled` | an operator | maintenance; the value is the reason |
| `hardware.tinkerbell.org/capt-deprovision-failed` | CAPT | the machine's [deprovision](DEPROVISIONING.md) failed, so the disks may still hold its data; the value says what failed |

Remove the annotation to make the Hardware available again:

```sh
kubectl annotate hardware <name> hardware.tinkerbell.org/capt-deprovision-failed-
```

## Metrics

Served on the manager's metrics endpoint:

| Metric | Type | Meaning |
| --- | --- | --- |
| `capt_hardware_claims_total` | counter | Hardware claimed for a machine |
| `capt_workflows_total{result}` | counter | provisioning Workflows finished: `succeeded`, `failed`, `timed_out` |
| `capt_provisioning_retries_total` | counter | provisioning Workflows recreated after a failure |
| `capt_provisioning_duration_seconds` | histogram | from claiming the Hardware to the Workflow succeeding, retries included |
| `capt_remediations_total{result}` | counter | [remediations](REMEDIATION.md) finished: `recovered`, `escalated` |
| `capt_deprovisions_total{result}` | counter | [deprovisions](DEPROVISIONING.md): `succeeded`, `failed`, `skipped` |

A Workflow's outcome is counted once: CAPT marks the Workflow `capt.tinkerbell.org/counted` when it counts
it, so a reconcile that reads the machine or the Workflow from a stale cache does not count it again.
