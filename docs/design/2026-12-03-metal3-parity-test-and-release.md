# Metal3 parity: hardware test and release runbook

| Field | Value |
| --- | --- |
| Status | Released 2026-12-16 (section 1); the hardware test (section 3) is still to run and needs the owner |
| Date | 2026-12-03 |
| Covers | Revision 2, section 9.5 item 1, of [the Metal3 feature discovery](2026-12-03-metal3-feature-discovery.md) |

Everything below is built, unit-tested, linted and released. None of it has run on hardware. This runbook
says what was released and what to try on which machine before relying on it.

## 1. What was released

| Repository | What | Release |
| --- | --- | --- |
| Tinkerbell fork | Reboot annotation, Hardware `Healthy` (Unknown when the BMC cannot be read), BMC TLS verification, Intel AMT `pinnedCertSHA256`, Secret watch, one Job at a time per BMC (`Queued`), one Workflow at a time per Hardware (`Queued`), Action retries with a distinct Kubernetes Job per attempt, zero timeout, NoCloud network-config | Tinkerbell `v0.29.0`, api `v0.29.0` (2026-12-14) |
| actions fork | `wipe` Action | on `main` (2026-12-16); `ghcr.io/tinkerbell-community/actions/wipe:latest` |
| CAPT | Conditions, retries, failure domains, metrics, label sync, `TinkerbellRemediation`, `spec.deprovision`, safe `clusterctl move`, counting once; `reuseInstalledImage`; machine pools | CAPT `v0.13.0` (2026-12-16) |
| CABPT | `spec.deprovision` and `reuseInstalledImage` absorbed in place; `resetOnDelete`, the Talos reset before power-off; machine pool members | CABPT `v0.12.0` (2026-12-16) |
| CACPPT | Restricted join for control planes | CACPPT `v0.12.0` (2026-12-13) |
| UniFi IPAM | `releasePolicy: Retain\|ClearReservation`; README describes the API key | UniFi `v0.6.0` (2026-12-16) |
| runtime-extensions | The Workflow gate is not ported: a local, unpushed branch (`chore/drop-workflow-gate`) removes it instead | none |

Upgrade order: Tinkerbell first (CAPT's remediation and deprovisioning drive Rufio Jobs and Workflows), then
CAPT and CABPT together, then UniFi. CAPT `v0.13.0` needs Tinkerbell `v0.29.0`, as `v0.12.0` does.

## 2. Checked before the release

In a kind cluster with Cluster API v1.14.3, the Tinkerbell v0.29.0 CRDs and CAPT built from the code
released as `v0.13.0`, with Workflows finished and Nodes registered by hand in place of Tinkerbell and the kubelets:

- A Cluster with one TinkerbellMachine and a machine pool: pausing the Cluster removed the
  `clusterctl.cluster.x-k8s.io/block-move` annotation and the owner references of every Workflow and Task;
  unpausing brought both back.
- `clusterctl move --dry-run` listed the `TinkerbellRemediationTemplate`, the `TinkerbellMachinePool` and its
  replicas.
- The machine pool: replicas created and adopted as Machines, each with its own provider ID in the user data;
  scale up and down; `deprovision` changed in place; a rollout one replica at a time; an unhealthy replica
  replaced through a MachineHealthCheck; deletion. See [MACHINEPOOLS.md](../MACHINEPOOLS.md).

Nothing in this list touched a BMC: the Hardware had none, so power Jobs and deprovisioning Workflows did
not run.

## 3. On hardware

Pick one worker of each BMC type (revision 2, question 1): a Redfish worker (one behind a NanoKVM), the Intel
AMT NUC and the X570D4I-2T with OpenBMC. Run every step on a worker whose data you can lose. Watch with
`kubectl get tinkerbellmachines,tinkerbellremediations,workflows,jobs.bmc.tinkerbell.org -A -w`.

| # | Test | How | Expect |
| --- | --- | --- | --- |
| 1 | Reboot annotation | `kubectl annotate hardware <hw> bmc.tinkerbell.org/reboot=$(date +%s)` | Exactly one Job; the machine power cycles; the annotation is handled once |
| 2 | Job queue | Annotate for a reboot while a power-off Job runs | The second Job has `Queued=True` naming the first, then runs |
| 3 | `Healthy` | Unplug a NanoKVM's network for a minute | `Healthy` turns Unknown with a message starting `BMCUnreachable`, then returns |
| 4 | Remediation | Point the worker MachineHealthCheck's `remediation.templateRef` at a `TinkerbellRemediationTemplate` (`retryLimit: 1`, short `timeoutSeconds`); make the Node NotReady for longer than the check's timeout, e.g. stop its kubelet with `talosctl service kubelet stop` | Power off Job, `out-of-service` taint, power on Job; the MachineHealthCheck deletes the remediation once the Node is Ready; the taint goes |
| 5 | Escalation | As 4, but keep the node broken | After the retry, `OwnerRemediated=False`; the MachineSet replaces the Machine |
| 6 | Deprovision, dry run | `spec.deprovision` with the `wipe` Action and `DRY_RUN: "true"`; scale the MachineDeployment down by one. By-id paths in `DEST_DISKS` need the Task to mount the host `/dev` | `<machine>-deprovision` Workflow runs; the log lists the regions it would zero; the power-off Job follows |
| 7 | Deprovision, real | As 6 without `DRY_RUN`, `DEST_DISKS` naming the install disk explicitly | The disk has no partition table afterwards; the Hardware is released |
| 8 | Forced failure | A machine whose install Task uses a nonexistent image | Attempts 1–3, each re-imaging; then `ProvisioningRetryLimitReached`, the last Workflow kept |
| 9 | One Workflow per Hardware | Create a second Workflow for a Hardware while one runs | The second shows `Queued` and starts after the first ends |
| 10 | Action retries | A Task whose Action fails once (`retries: 1`) | The second attempt runs in a new Kubernetes Job or container; the first is cleaned up |

Steps 4 and 5 replace a worker; keep `maxInFlight: 1`. Do not run them on control plane machines: their
MachineHealthCheck never remediates, by design (revision 2, 9.4).

## 4. After the tests

- Point the worker MachineHealthChecks at the `TinkerbellRemediationTemplate` for good, if steps 4 and 5
  behaved.
- Add the `wipe` deprovision Task to the worker templates, if step 7 behaved, with `DEST_DISKS` explicit.
- Record anything that differed from the table in the discovery document's section 9.

## 5. What stays untested even after this

- The Kubernetes agent runtime, unless the fleet's agents use it.
- Intel AMT with BMC TLS verification on and a pinned certificate (`intelAMT.pinnedCertSHA256`), unless tried on the NUC.
- `clusterctl move` of a cluster with a remediation in progress (unit-tested only).
- Machine pools, `reuseInstalledImage` and `resetOnDelete` on hardware: section 3 predates them. Try a pool of
  two workers, a rollout of it, and a worker deleted and recreated with both reuse settings on.
- `wipe` refusing a disk the host has mounted: the kernel's answer to the exclusive open is faked in the tests.
