# Metal3 parity: hardware test and release runbook

| Field | Value |
| --- | --- |
| Status | Ready to run; needs the owner (hardware access, releases) |
| Date | 2026-12-03 |
| Covers | Revision 2, section 9.5 item 1, of [the Metal3 feature discovery](2026-12-03-metal3-feature-discovery.md) |

Everything below is built, unit-tested and linted on local branches. None of it has run on hardware or been
released. This runbook says what to release, in which order, and what to try on which machine before relying
on it.

## 1. What is ready, where

| Repository | Branch | What | Suggested release |
| --- | --- | --- | --- |
| Tinkerbell fork | `v1alpha2-migration` (pushed) | Reboot annotation, Hardware `Healthy`, BMC TLS verification, Action retries, zero timeout, NoCloud network-config | with the branches below |
| Tinkerbell fork | `feat/rufio-bmc-reset` | Rufio `bmcReset` Job operation; Secret watch; one Job at a time per BMC (`Queued`); `Healthy` Unknown when the BMC cannot be read; Intel AMT `pinnedCertSHA256` | merge into `v1alpha2-migration` |
| Tinkerbell fork | `fix/agent-action-retries` | Retried Actions: a distinct Kubernetes Job per attempt; containerd discards failed attempts | merge into `v1alpha2-migration` |
| Tinkerbell fork | `feat/workflow-fifo-per-hardware` | One Workflow at a time per Hardware (`Queued` condition); Running served first; enrollment skips busy Hardware | merge into `v1alpha2-migration` |
| | | | Tinkerbell `v0.29.0`, api `v0.29.0` (API additions) |
| actions fork | `feat/wipe` | `wipe` Action | merge to `main`; CI publishes `ghcr.io/tinkerbell-community/actions/wipe` |
| CAPT | `feat/metal3-parity` | Conditions, retries, failure domains, metrics, label sync, `TinkerbellRemediation`, `spec.deprovision`, safe `clusterctl move`, counting once | CAPT `v0.12.0` |
| CAPT | `feat/reuse-installed-image` | Power on instead of re-imaging | conflicts with `feat/metal3-parity`; rebase after it |
| CABPT | `feat/allow-deprovision`, `feat/reset-on-delete` | `spec.deprovision` absorbed in place; Talos reset before power-off | CABPT `v0.12.0` |
| CACPPT | `feat/restrict-join` | Restricted join for control planes | CACPPT `v0.12.0` |
| UniFi IPAM | `feat/release-policy` | `releasePolicy: Retain\|ClearReservation`; README describes the API key | UniFi `v0.6.0` |
| runtime-extensions | `feat/workflow-gate-v1alpha2` | Workflow gate on `v1alpha2`; architecture doc corrected | only if the extensions are deployed |

Order: Tinkerbell first (CAPT's remediation and deprovisioning drive Rufio Jobs and Workflows), then the wipe
image, then CAPT, CABPT and CACPPT together, then UniFi. Each is independent of the others at the API level:
CAPT still builds against the Tinkerbell api module `v0.28.1`.

## 2. Before touching hardware

1. Merge the three Tinkerbell branches into `v1alpha2-migration`, run `go test ./...` at the root and in
   `api/`, the linter, and the CRD regeneration check; then release.
2. In a kind cluster with CAPI, CAPT built from `feat/metal3-parity`, and the Tinkerbell CRDs:
   - create a Cluster with one TinkerbellMachine and a fake Workflow, pause the Cluster, and check that the
     `clusterctl.cluster.x-k8s.io/block-move` annotation goes and the Workflow loses its owner reference;
     unpause and check both come back;
   - run `clusterctl move --dry-run` and check that the `TinkerbellRemediationTemplate` is listed.

## 3. On hardware

Pick one worker of each BMC type (revision 2, question 1): a Redfish worker (one behind a NanoKVM), the Intel
AMT NUC and the X570D4I-2T with OpenBMC. Run every step on a worker whose data you can lose. Watch with
`kubectl get tinkerbellmachines,tinkerbellremediations,workflows,jobs.bmc.tinkerbell.org -A -w`.

| # | Test | How | Expect |
| --- | --- | --- | --- |
| 1 | Reboot annotation | `kubectl annotate hardware <hw> bmc.tinkerbell.org/reboot=$(date +%s)` | Exactly one Job; the machine power cycles; the annotation is handled once |
| 2 | BMC reset | A Job with `bmcReset: {type: Warm}` on the OpenBMC board and on one Redfish endpoint | The Job completes only after the BMC went down and answers again (or after 2 minutes if it never went down); a later operation in the same Job runs after it |
| 3 | Job queue | Annotate for a reboot while a power-off Job runs | The second Job has `Queued=True` naming the first, then runs |
| 4 | `Healthy` | Unplug a NanoKVM's network for a minute | `Healthy` turns Unknown with a message starting `BMCUnreachable`, then returns |
| 5 | Remediation | Point the worker MachineHealthCheck's `remediation.templateRef` at a `TinkerbellRemediationTemplate` (`retryLimit: 1`, short `timeoutSeconds`); make the Node NotReady for longer than the check's timeout, e.g. stop its kubelet with `talosctl service kubelet stop` | Power off Job, `out-of-service` taint, power on Job; the MachineHealthCheck deletes the remediation once the Node is Ready; the taint goes |
| 6 | Escalation | As 5, but keep the node broken | After the retry, `OwnerRemediated=False`; the MachineSet replaces the Machine |
| 7 | Deprovision, dry run | `spec.deprovision` with the `wipe` Action and `DRY_RUN: "true"`; scale the MachineDeployment down by one. By-id paths in `DEST_DISKS` need the Task to mount the host `/dev` | `<machine>-deprovision` Workflow runs; the log lists the regions it would zero; the power-off Job follows |
| 8 | Deprovision, real | As 7 without `DRY_RUN`, `DEST_DISKS` naming the install disk explicitly | The disk has no partition table afterwards; the Hardware is released |
| 9 | Forced failure | A machine whose install Task uses a nonexistent image | Attempts 1–3, each re-imaging; then `ProvisioningRetryLimitReached`, the last Workflow kept |
| 10 | One Workflow per Hardware | Create a second Workflow for a Hardware while one runs | The second shows `Queued` and starts after the first ends |
| 11 | Action retries | A Task whose Action fails once (`retries: 1`) | The second attempt runs in a new Kubernetes Job or container; the first is cleaned up |

Steps 5 and 6 replace a worker; keep `maxInFlight: 1`. Do not run them on control plane machines: their
MachineHealthCheck never remediates, by design (revision 2, 9.4).

## 4. After the tests

- Point the worker MachineHealthChecks at the `TinkerbellRemediationTemplate` for good, if steps 5 and 6
  behaved.
- Add the `wipe` deprovision Task to the worker templates, if step 8 behaved, with `DEST_DISKS` explicit.
- Record anything that differed from the table in the discovery document's section 9.

## 5. What stays untested even after this

- The Kubernetes agent runtime, unless the fleet's agents use it.
- Intel AMT with BMC TLS verification on and a pinned certificate (`intelAMT.pinnedCertSHA256`), unless tried on the NUC.
- `clusterctl move` of a cluster with a remediation in progress (unit-tested only).
- `wipe` refusing a disk the host has mounted: the kernel's answer to the exclusive open is faked in the tests.
