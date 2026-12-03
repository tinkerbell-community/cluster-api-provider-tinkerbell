# Metal3 parity features: design

Date: 2026-12-03. Status: implementation requested by the user on 2026-12-03 ("start designing, planning and
implementing all recommended features we can take"). Decisions marked **(Claude's call)** were made without the user
and are the first things to check.

Source: `docs/design/2026-12-03-metal3-feature-discovery.md` (the discovery document), sections 6 and 7.

## Scope

In scope, by repository:

| # | Feature | Repository | Discovery ref |
| --- | --- | --- | --- |
| A1 | TinkerbellMachine conditions, `Ready` summary, events | CAPT | Tier 1 #5 |
| A2 | Keep Hardware in maintenance or with a failed deprovision out of selection | CAPT | Defect 3, Tier 1 #3 |
| A3 | Bounded re-provisioning after a failed or timed-out Workflow | CAPT | Tier 1 #4, Defect 6 |
| A4 | Failure domains | CAPT | Tier 1 #1 |
| A5 | Prometheus metrics | CAPT | Tier 1 #5 |
| A6 | Workload-cluster access and Hardware-to-Node label sync | CAPT | Tier 2 #7 |
| A7 | Reboot-first remediation (`TinkerbellRemediation`) | CAPT | Tier 1 #2 |
| A8 | Deprovision Tasks (cleaning on delete) | CAPT | Tier 1 #3 |
| B1 | Action without `timeoutSeconds` must not time out at once | Tinkerbell fork | Defect 4 |
| B2 | Carry Action `retries` to the agent | Tinkerbell fork | Defect 2 |
| B3 | Verify BMC TLS certificates (opt-in) | Tinkerbell fork | Defect 1 |
| B4 | Reboot requests on Hardware | Tinkerbell fork | Tier 2 #9 |
| B5 | `Healthy` condition on Hardware from BMC component health | Tinkerbell fork | Tier 2 #9 |
| B6 | Correct the stale docs the inventory found | Tinkerbell fork | Defect 7 |
| C1 | Release policy for UniFi fixed-IP reservations | UniFi IPAM provider | Defect 5 |
| D1 | Refresh the unreleased disk-reuse branches onto current mains | CABPT | Tier 1 #3 |

Deferred **(Claude's call)**, each because it depends on an open question in the discovery document (section 8):

- Several addresses per machine (Tier 2 #6): no second network is known to be planned.
- BIOS and firmware management through Rufio (Tier 2 #8): bmclib support for our BMCs is unverified, and the
  value for AMT NUCs and Raspberry Pis is nil.
- Exclusive use of Hardware in Tinkerbell (Tier 2 #10): depends on whether the runtime-extensions Workflow webhook
  is deployed.
- A per-failure-domain IP pool (follow-up to A4): needs the answer to question 1 first.
- All of Tier 3.

Out of scope: releases, pushes, merges and anything run against the live cluster. Work happens on feature branches in
worktrees: CAPT `feat/metal3-parity` (stacked on `docs/metal3-feature-discovery`), Tinkerbell `feat/metal3-parity`
from `v1alpha2-migration` (v0.28.8), UniFi `feat/release-policy` from `main`, CABPT `feat/reset-on-delete` rebased.

## Constraints

- CAPT builds against Cluster API v1.12.5 and controller-runtime v0.23.3, and serves v1beta2 (storage) and v1beta1
  (conversion). Every new v1beta2 field must survive a v1beta1 round trip through the conversion annotation CAPT
  already uses (`pkg/conversion`), and the CRDs, webhooks and RBAC must be regenerated (`make generate`).
- New behaviour is opt-in or keeps today's behaviour by default, except where today's behaviour is a defect with no
  user who could depend on it (B1, B2).
- Nothing may make CAPT re-image a provisioned machine (the in-place update contract depends on it).
- CAPT must keep working against a remote Tinkerbell cluster (`--external-kubeconfig`), where Tinkerbell objects are
  linked to machines by labels, not owner references.
- Tinkerbell's `api/` is a separate Go module (released as `api/v0.28.x`). A change there is needed only for B5.

## A1. Conditions and events (CAPT)

TinkerbellMachine gains these condition types, all `metav1.Condition`:

| Type | True when | False reasons |
| --- | --- | --- |
| `HardwareSelected` | a Hardware is claimed | `NoHardwareAvailable` (message names the failure domain when one applies), `HardwareClaimConflict` (transient) |
| `IPAddressClaimed` | unchanged | unchanged |
| `Provisioned` | the Workflow succeeded, or the Hardware carries the provisioned annotation | `WaitingForWorkflow`, `WorkflowRunning` (message: task and action), `WorkflowNotRendered`, `WorkflowFailed`, `WorkflowTimedOut` (message: failed action and its message, attempt N of M), `ProvisioningRetryLimitReached` |
| `Deleting` | (set only while deleting) | `DeprovisioningHardware`, `PoweringOffHardware`, `ReleasingHardware` |
| `Ready` | summary of `HardwareSelected`, `IPAddressClaimed` (when present) and `Provisioned` | as the summarised condition |

`Ready` is computed with `sigs.k8s.io/cluster-api/util/conditions.SetSummaryCondition`, so the Machine controller
mirrors it into the Machine's `InfrastructureReady` condition. The failed action's message comes from the Workflow's
`status.metadata.action.message`. Conditions are set where the corresponding state is decided, not recomputed from
scratch, and errors still return to the caller as today, so behaviour changes only in what is reported.

## A2. Hardware that must not be selected (CAPT)

Hardware is left out of selection (it is never claimed) when it carries either annotation:

- `tinkerbell.org/disabled`: Tinkerbell's existing "master switch" annotation, which nothing enforces today
  (discovery defect 3). CAPT gives it the meaning the Hardware example in Tinkerbell's docs suggests ("hardware is
  under maintenance"). This is Metal3's `capm3.metal3.io/unhealthy` exclusion. **(Claude's call)**: honouring the
  existing annotation rather than inventing a CAPT one.
- `hardware.tinkerbell.org/capt-deprovision-failed`: written by A8 when cleaning failed, so a host that may still
  hold the previous cluster's data is not handed to another machine until an operator removes the annotation.

Hardware already claimed by the machine is not affected: an annotation added later does not take it away.
Annotations cannot be label-selected, so the filter runs after the List.

## A3. Bounded re-provisioning (CAPT)

Today a Workflow in `Failed` or `Timeout` makes every reconcile return the same error forever. Instead:

- New flag `--max-provisioning-attempts` (default **3**, minimum 1) **(Claude's call;** Metal3's default is 5
  retries; each of our attempts re-images, typically 5–15 minutes**)**.
- New status field `TinkerbellMachine.status.provisioningAttempts` (int32), set to 1 when the first Workflow is
  created and incremented each time CAPT recreates it.
- On `Failed`/`Timeout` with attempts remaining: record the `Provisioned=False` reason and a Warning event naming the
  failed action, delete the Workflow (and the Tasks and Template CAPT created for it), and requeue; the next
  reconcile creates a fresh Workflow through the existing path. Hardware with a BMC is booted into the installer again
  by the Workflow's boot options; Hardware without one relies on the agent still running, as today.
- When attempts are exhausted: `Provisioned=False`, reason `ProvisioningRetryLimitReached`, the Workflow is kept for
  inspection, and reconcile stops returning an error (it requeues no further on its own). A MachineHealthCheck or an
  operator deleting the Machine takes it from there. Deleting the failed Workflow by hand resets nothing; incrementing
  stays monotonic so a human can see the history.
- A provisioned machine is never touched: the check is only reached before the provisioned annotation exists.

## A4. Failure domains (CAPT)

API (v1beta2, carried through v1beta1 conversion):

```go
// TinkerbellClusterSpec
// FailureDomains are the failure domains machines of this cluster can be placed in. Hardware belongs to
// the failure domain its infrastructure.cluster.x-k8s.io/failure-domain label names.
// +listType=map +listMapKey=name +kubebuilder:validation:MaxItems=64
FailureDomains []clusterv1.FailureDomain `json:"failureDomains,omitempty"`

// TinkerbellClusterStatus
FailureDomains []clusterv1.FailureDomain `json:"failureDomains,omitempty"`

// TinkerbellMachineStatus
// FailureDomain is the failure domain of the selected Hardware.
FailureDomain string `json:"failureDomain,omitempty"`
```

- The cluster controller copies `spec.failureDomains` into `status.failureDomains`; Cluster API surfaces them on the
  Cluster, and CACPPT already spreads control plane machines across them.
- Hardware label key: `infrastructure.cluster.x-k8s.io/failure-domain` **(Claude's call;** the same key CAPM3 uses**)**.
- Selection: when `Machine.spec.failureDomain` is set, every required affinity term gets the requirement
  `infrastructure.cluster.x-k8s.io/failure-domain = <domain>`. **Strict**: no fallback to other domains (Metal3 is
  moving to strict by default). With no free Hardware in the domain, `HardwareSelected=False` with reason
  `NoHardwareAvailable` and a message naming the domain.
- `status.failureDomain` is the claimed Hardware's label value, whether or not the Machine asked for a domain, so
  Cluster API reports where every machine actually is.
- MachineDeployments must set `spec.template.spec.failureDomain` themselves, as with any provider.

## A5. Metrics (CAPT)

Registered on controller-runtime's metrics registry, prefix `capt_`:

- `capt_hardware_claims_total` counter.
- `capt_workflows_total{result="succeeded|failed|timed_out"}` counter.
- `capt_provisioning_retries_total` counter.
- `capt_provisioning_duration_seconds` histogram: from Hardware claim to Workflow success, measured from the
  `HardwareSelected` condition's transition time to avoid new state.
- `capt_remediations_total{result="recovered|escalated"}` counter (A7).
- `capt_deprovisions_total{result="succeeded|failed|skipped"}` counter (A8).

## A6. Workload-cluster access and label sync (CAPT)

CAPT gets Cluster API's `clustercache` (as KCP and CAPM3 do), wired in `main.go` with a kubeconfig-Secret-only cache.
It is needed by A6 and A7. Failure to reach a workload cluster is never fatal to the machine reconcile: features that
need it report and requeue.

Label sync, opt-in on the cluster:

```go
// TinkerbellClusterSpec
// NodeLabelSync copies labels from each machine's Hardware to its Node.
NodeLabelSync *NodeLabelSync `json:"nodeLabelSync,omitempty"`

type NodeLabelSync struct {
	// Prefixes are the label key prefixes copied, such as "example.com/" or "topology.kubernetes.io/".
	// +kubebuilder:validation:MinItems=1 +kubebuilder:validation:MaxItems=16
	Prefixes []string `json:"prefixes"`
}
```

- For a provisioned machine with `Machine.status.nodeRef`, every Hardware label whose key starts with a listed prefix
  is set on the Node; labels CAPT synced before and that the Hardware no longer has are removed. The set of synced keys
  is recorded on the Node in annotation `capt.tinkerbell.org/synced-labels` (comma separated), so only labels CAPT
  wrote are ever removed.
- The webhook rejects prefixes in the `kubernetes.io` and `k8s.io` domains (as CAPM3 #3597 does), except
  `topology.kubernetes.io/` **(Claude's call;** zone and region labels are the main use and are not set by the
  kubelet**)**, and rejects CAPT's own `capt.tinkerbell.org/` keys.
- Runs on every machine reconcile once provisioned (resync bounded by `--sync-period`); a patch is sent only when
  something differs.

## A7. Reboot-first remediation (CAPT)

New kinds, v1beta2 only (no v1beta1 served version, like TinkerbellClusterTemplate), group
`infrastructure.cluster.x-k8s.io`:

```go
type TinkerbellRemediationTemplate struct { Spec TinkerbellRemediationTemplateSpec } // spec.template.spec
type TinkerbellRemediationSpec struct {
	// Strategy is how the machine is remediated.
	Strategy RemediationStrategy `json:"strategy,omitempty"`
}
type RemediationStrategy struct {
	// Type is the remediation. Only Reboot exists: a hard power cycle through the BMC.
	// +kubebuilder:validation:Enum=Reboot +kubebuilder:default=Reboot
	Type string `json:"type,omitempty"`
	// RetryLimit is how many power cycles are tried before the machine is handed back to its owner.
	// +kubebuilder:default=1 +kubebuilder:validation:Minimum=1 +kubebuilder:validation:Maximum=10
	RetryLimit int32 `json:"retryLimit,omitempty"`
	// TimeoutSeconds is how long to wait after power-on for the machine to be healthy again.
	// +kubebuilder:default=600 +kubebuilder:validation:Minimum=120
	TimeoutSeconds int32 `json:"timeoutSeconds,omitempty"`
}
type TinkerbellRemediationStatus struct {
	// Phase: Running (power cycle issued), Waiting (powered on, waiting for health), Escalated (handed to the owner).
	Phase string `json:"phase,omitempty"`
	RetryCount int32 `json:"retryCount,omitempty"`
	LastRemediated *metav1.Time `json:"lastRemediated,omitempty"`
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}
```

Cluster API's MachineHealthCheck creates a `TinkerbellRemediation` named after the unhealthy Machine, owned by it,
from the template its `spec.remediation.templateRef` names; it deletes the object when the Machine is healthy again.

Controller flow:

1. Resolve Machine (same name), TinkerbellMachine, Hardware. Paused cluster or Machine: do nothing.
2. Hardware without a BMC, or machine not provisioned: escalate at once.
3. **Running**: create Rufio Job `<machine>-remediation-<retryCount>` with `PowerActionHardOff`. When it completes, and
   the workload cluster is reachable and the Node exists, add the taint `node.kubernetes.io/out-of-service:NoExecute`
   so stateful pods and their volumes are released (Metal3's fencing). Then create Job `...-on` with `PowerActionOn`;
   on completion set `lastRemediated`, phase **Waiting**.
4. **Waiting**: if `timeoutSeconds` passes and the object still exists (the MachineHealthCheck has not declared the
   Machine healthy), increment `retryCount`; below `retryLimit` go back to Running, otherwise escalate.
5. **Escalate**: set the Machine's `OwnerRemediated` condition to False (v1beta2 and v1beta1 forms, reason
   `WaitingForRemediation`) so its MachineSet or CACPPT replaces it, using their own safety checks; phase
   **Escalated**; no further action.
6. Finalizer: on deletion (Machine healthy, or Machine gone), remove the out-of-service taint CAPT added, if the Node
   still exists and the cluster is reachable.

**(Claude's call)**: the remediation is meant for workers; control planes can use it, but CACPPT's own remediation
already handles them with quorum checks, and the documentation will say so. CAPT needs `patch` on
`machines/status` (new RBAC) for step 5, and `get;list;watch;patch` on workload Nodes through the cluster cache.

## A8. Deprovision Tasks (CAPT)

```go
// TinkerbellMachineConfig
// Deprovision is run on the Hardware when the machine is deleted, before it is powered off and released.
Deprovision *Deprovision `json:"deprovision,omitempty"`

type Deprovision struct {
	// Tasks are run in order, as spec.tasks are. Typically they boot the installer environment and wipe the disks.
	// +listType=map +listMapKey=name +kubebuilder:validation:MinItems=1 +kubebuilder:validation:MaxItems=8
	Tasks []MachineTask `json:"tasks"`
	// TimeoutSeconds bounds the whole run.
	// +kubebuilder:default=1800 +kubebuilder:validation:Minimum=60
	TimeoutSeconds int32 `json:"timeoutSeconds,omitempty"`
}
```

Deletion order becomes: remove the provisioning Workflow and its Tasks (as today) → clear the Hardware's user data →
**if `deprovision` is set, the Hardware was provisioned and it has a BMC**: create Workflow `<machine>-deprovision`
(inline Tasks named `<machine>-deprovision-<name>`, same task resolution and boot-option defaults as `spec.tasks`,
`timeoutSeconds` on the Workflow), and wait. On success continue; on `Failed`/`Timeout` record a Warning event, write
`hardware.tinkerbell.org/capt-deprovision-failed: <reason>` on the Hardware (A2 then keeps it out of selection),
and continue **(Claude's call:** deletion must not hang; the quarantine annotation keeps the uncleaned host from being
reused**)** → power off → release → release the IP claim. Hardware without a BMC, or never provisioned, skips the
Workflow with an event (`capt_deprovisions_total{result="skipped"}`). `deprovision` stays mutable: it is read at
deletion time, so a template change applies to existing machines when they are next deleted, and the in-place update
extension can absorb it (CABPT's allowlist needs `spec.deprovision` added, noted for D1's follow-up). The webhook
validates it like `spec.tasks` (no `references` in inline Tasks).

The documentation includes an example wipe Task built from a stock image (`wipefs -a` and `blkdiscard` on the
Hardware's `storageDevices`) and notes that CABPT's `resetOnDelete` is the Talos-native alternative.

## B1. Action timeout of zero (Tinkerbell)

`tink/agent/agent.go` wraps each Action in `context.WithTimeout(TimeoutSeconds)`, so an Action without
`timeoutSeconds` gets a zero deadline. Treat `TimeoutSeconds <= 0` as "no per-action deadline"
(`context.WithCancel`); the Task and Workflow timeouts the controller enforces still apply.

## B2. Action retries (Tinkerbell)

Add `int64 retries = 13;` to `ActionResponse` (`pkg/proto/get_action_response.proto`), regenerate with the repo's
buf setup, set it in `tink/server/internal/grpc/grpc.go` from the Action's `retries`, and read it in the agent's
gRPC transport instead of the hard-coded `0`. Old agents ignore the new field (one attempt, as today); new agents
talking to old servers see 0 and make one attempt. The retries share the Action's single deadline, as the agent loop
already does.

## B3. BMC TLS verification (Tinkerbell)

- New flags `--rufio-verify-bmc-tls` (default **false**) and `--rufio-bmc-ca-file` (PEM bundle, optional).
- When enabled, a connection whose `insecureTLS` is false gets `bmclib.WithSecureTLS(pool)`, where `pool` is the
  system pool plus the CA file. Connections with `insecureTLS: true` are unchanged.
- When disabled (default), behaviour is unchanged, and Rufio logs once per BMC host per process that its certificate
  is not being verified although `insecureTLS` is false.
- **(Claude's call)**: off by default because most BMCs present self-signed certificates and turning verification on
  silently would break every boot and power operation on the live cluster. The release notes tell operators to set
  `insecureTLS: true` (or provide a CA) on BMCs that need it before enabling the flag. The Helm chart exposes both
  flags.

## B4. Reboot requests on Hardware (Tinkerbell)

Annotation `bmc.tinkerbell.org/reboot` on a Hardware, value `hard` (default when empty) or `soft`. Rufio's Hardware
reconciler creates a Job `<hardware>-reboot-<n>` that references the Hardware, with `[off, on]` for hard or
`[soft, on]` for soft, then removes the annotation in the same reconcile (the Job is the record). Hardware without a
BMC connection: an event, and the annotation is removed. Metal3's `reboot.metal3.io` is the model; there is no
desired-power-state field **(Claude's call:** Jobs already cover power changes; only the one-gesture reboot is
missing**)**.

## B5. Healthy condition (Tinkerbell)

Rufio already collects component health (`ComponentStatus`) into `status.attributes.outOfBand`. Add condition type
`Healthy` (const in `api/v1alpha2/tinkerbell/bmc`, so the api module needs a release before CAPT can name it; CAPT
does not need to) set from the worst component status after each inventory collection: `True` when everything
reported is OK, `False` with the failing components listed when any is critical or warning, `Unknown` when the BMC
reports no health. Nothing acts on it yet; it is for people and dashboards.

## B6. Docs (Tinkerbell)

- `docs/technical/v1alpha2/templating.md`: `.hardware.spec.attributes.arch` → `.hardware.spec.arch`.
- Document `tinkerbell.org/disabled` as what it is: a human-readable reason on Workflows (whose switch is
  `spec.disabled`) and, on Hardware, a maintenance marker that CAPT honours (A2); Tinkerbell itself does not act on it.
- Document `retries`, `timeoutSeconds: 0`, the TLS flags and the reboot annotation where Actions and Hardware are
  documented.

## C1. UniFi fixed-IP release policy

- `IPPool.spec.releasePolicy`: `Retain` (default, today's behaviour) or `ClearReservation`.
- With `ClearReservation`, `ReleaseAddress` finds the UniFi client with the claim's MAC and, if its fixed IP is the
  address being released, clears the fixed-IP reservation and its local DNS record. The client record itself is
  **never deleted**: it may be a device UniFi knew before CAPI did, with its own name and history **(Claude's call)**.
- A pool `preAllocations` entry still pins the address for the next claim of the same name, which recreates the
  reservation.

## D1. Disk-reuse branches (CABPT, CAPT)

CABPT `feat/reset-on-delete` is rebased onto `main` (v0.11.0, which added `restrictJoin`); the README, types and
conversion conflicts are resolved and the suite run. CAPT `feat/reuse-installed-image` is already on CAPT's `main`;
it will conflict with A2, A3 and A8 in `hardware.go` and `scope.go`, which is resolved when the user decides to merge
both. Neither is merged or released here: the user wanted them tried on hardware first.

## Testing

- CAPT: unit tests with fake clients for each feature (the existing `controller/machine` test style), envtest where
  webhooks or CRD defaults matter, conversion round-trip tests for every new field.
- Tinkerbell: unit tests next to the changed code; B2 gets a server-to-agent test through the gRPC transport.
- UniFi: tests with the existing fake UniFi API.
- Nothing is run against real hardware or the live cluster; that is the main open risk, recorded in each plan.
