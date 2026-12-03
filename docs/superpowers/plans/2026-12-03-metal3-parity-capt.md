# Metal3 parity in CAPT: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or
> superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add conditions, Hardware quarantine, bounded re-provisioning, failure domains, metrics, Node label sync,
reboot-first remediation and deprovision Tasks to CAPT.

**Architecture:** Everything lives in the existing TinkerbellMachine and TinkerbellCluster controllers, except
remediation, which gets its own kinds and controller. Workload-cluster access goes through Cluster API's `clustercache`.
New v1beta2 fields round-trip through v1beta1 via the existing conversion-data annotation.

**Tech Stack:** Go 1.26, Cluster API v1.12.5, controller-runtime v0.23.3, Tinkerbell API module v0.28.1 (fork),
gomega tests with controller-runtime fake clients.

**Spec:** `docs/superpowers/specs/2026-12-03-metal3-parity-design.md` (sections A1–A8).

## Global Constraints

- Branch `feat/metal3-parity`, worktree `/home/appkins/src/tinkerbell-community/cluster-api-provider-tinkerbell.metal3`.
  No push, merge or release.
- Every new v1beta2 field must be restored by the v1beta1 converters in `api/v1beta1/conversion.go` (stash pattern
  already used for `Tasks`, `References`, `Vars`), with a round-trip test in `api/v1beta1/conversion_test.go`.
- After any API change: `make generate` (deepcopy, CRDs, webhooks, RBAC) and commit the generated files.
- Nothing may re-image a provisioned machine; the provisioned short-circuit in `scope.reconcile` stays first.
- Remote Tinkerbell (`--external-kubeconfig`) keeps working: Tinkerbell objects are found by the
  `capt.tinkerbell.org/machine-name|machine-namespace` labels, not owner references.
- Test command for a task: `go test ./api/... ./controller/... ./webhooks/... -count=1`. Final check also runs
  `go vet ./...` and `GOTOOLCHAIN=go1.26.8 make lint` (the system Go breaks the lint binary; see memory
  capt-lint-toolchain-mismatch).

## Review Focus

1. A Workflow that fails after CAPT already marked the machine provisioned (it must not be retried or re-imaged).
2. Upgrading from v0.11.0: machines with a Failed Workflow and `provisioningAttempts` unset (treated as attempt 1).
3. Remediation while the cluster or Machine is paused, and when the workload cluster is unreachable (taint step is
   skipped, power cycle still happens).
4. Deprovision when the Hardware has no BMC, was never provisioned, or is already gone (all must still release).
5. Label sync must never remove a Node label CAPT did not write.

---

### Task 1: Conditions and `Ready` summary (spec A1)

**Files:**
- Modify: `api/v1beta2/conditions.go` (constants)
- Create: `controller/machine/conditions.go`, `controller/machine/conditions_test.go`
- Modify: `controller/machine/scope.go` (`Reconcile`, `reconcile`, `DeleteMachineWithDependencies`)

**Interfaces:**
- Produces (api/v1beta2): `HardwareSelectedCondition`, `ProvisionedCondition`, `DeletingCondition = "Deleting"`;
  reasons `HardwareSelectedReason`, `NoHardwareAvailableReason`, `HardwareClaimConflictReason`, `ProvisionedReason`,
  `WaitingForWorkflowReason`, `WorkflowRunningReason`, `WorkflowNotRenderedReason`, `WorkflowFailedReason`,
  `WorkflowTimedOutReason`, `ProvisioningRetryLimitReachedReason`, `DeprovisioningHardwareReason`,
  `PoweringOffHardwareReason`, `ReleasingHardwareReason`.
- Produces (controller/machine): `func (scope *machineReconcileScope) setCondition(conditionType string, status metav1.ConditionStatus, reason, message string)`;
  `func (scope *machineReconcileScope) setReadySummary()`;
  `func workflowStatusMessage(wf *tinkv2.Workflow) string` (task/action names and the action's message).

- [ ] **Step 1: Write failing tests** in `conditions_test.go`:
  - `TestReadySummaryFollowsProvisioned`: with HardwareSelected=True and Provisioned=False/WorkflowRunning, `Ready` is
    False with reason from Provisioned; after Provisioned=True, `Ready` is True. IPAddressClaimed absent is ignored.
  - `TestReconcileSetsNoHardwareAvailable`: reconcile with no matching Hardware leaves `HardwareSelected=False`,
    reason `NoHardwareAvailable`, and the reconcile error unchanged.
  - `TestReconcileReportsWorkflowProgress`: Workflow in Running with task "install", action "image2disk" gives
    `Provisioned=False`, reason `WorkflowRunning`, message containing both names; Success gives `Provisioned=True`.
  - `TestReconcileReportsFailedAction`: Workflow Failed with action message "disk not found" gives reason
    `WorkflowFailed` and the message in the condition.
- [ ] **Step 2: Run** `go test ./controller/machine/ -run 'TestReadySummary|TestReconcileSetsNoHardware|TestReconcileReports' -count=1`.
  Expected: FAIL (undefined constants/functions).
- [ ] **Step 3: Implement.** `setCondition` wraps `sigs.k8s.io/cluster-api/util/conditions.Set` with
  `ObservedGeneration` from the TinkerbellMachine. `setReadySummary` calls `conditions.SetSummaryCondition(tm, tm,
  clusterv1.ReadyCondition, conditions.ForConditionTypes{HardwareSelected, IPAddressClaimed, Provisioned},
  conditions.IgnoreTypesIfMissing{IPAddressClaimed})` and logs (does not return) an error. Set conditions where the
  state is decided: `ensureHardware` outcome in `Reconcile` (map `ErrNoHardwareAvailable` and `errHardwareClaimRequeue`),
  each Workflow state branch in `reconcile` and the provisioned short-circuit, and each step of
  `DeleteMachineWithDependencies`. Call `setReadySummary` in the deferred function in `Reconcile` before the patch.
- [ ] **Step 4: Run** the Step 2 command and the task test command. Expected: PASS.
- [ ] **Step 5: Commit** `feat(machine): report hardware selection, provisioning and deletion as conditions`.

### Task 2: Keep quarantined Hardware out of selection (spec A2)

**Files:** Modify `controller/machine/hardware.go`; test in `controller/machine/hardware_test.go`.

**Interfaces:**
- Produces: `HardwareDisabledAnnotation = "tinkerbell.org/disabled"`,
  `HardwareDeprovisionFailedAnnotation = "hardware.tinkerbell.org/capt-deprovision-failed"`,
  `func selectable(hw *tinkv2.Hardware) bool`.

- [ ] **Step 1: Write failing test** `TestHardwareForMachineSkipsQuarantinedHardware`: three unowned Hardware, one with
  each annotation; selection returns the third. With only the two annotated, `ErrNoHardwareAvailable`. Hardware
  already owned by the machine and carrying `tinkerbell.org/disabled` is still returned (claims are not revoked).
- [ ] **Step 2: Run** `go test ./controller/machine/ -run TestHardwareForMachineSkipsQuarantined -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement** the filter in `hardwareForMachine` after the per-term List, before sorting.
- [ ] **Step 4: Run** Step 2 and the task test command. Expected: PASS.
- [ ] **Step 5: Commit** `feat(machine): never select Hardware in maintenance or with a failed deprovision`.

### Task 3: Bounded re-provisioning (spec A3)

**Files:** Modify `api/v1beta2/tinkerbellmachine.go` (status), `api/v1beta1/conversion.go`, `controller/machine/scope.go`,
`controller/machine/tinkerbellmachine.go` (reconciler field), `main.go` (flag); tests in `controller/machine/scope_test.go`
and `api/v1beta1/conversion_test.go`.

**Interfaces:**
- Consumes: Task 1 condition helpers and reasons.
- Produces: `TinkerbellMachineStatus.ProvisioningAttempts int32 json:"provisioningAttempts,omitempty"`;
  `TinkerbellMachineReconciler.MaxProvisioningAttempts int` (0 means the default, 3);
  `DefaultMaxProvisioningAttempts = 3`; flag `--max-provisioning-attempts`;
  `func (scope *machineReconcileScope) retryProvisioning(wf *tinkv2.Workflow) error`.

- [ ] **Step 1: Write failing tests** in `scope_test.go`:
  - `TestFailedWorkflowIsRecreated`: attempts=1, max=3, Workflow Failed → Workflow and the machine's inline Tasks
    deleted, reconcile returns nil, `Provisioned=False/WorkflowFailed`, a Warning event; next reconcile creates a
    Workflow and attempts becomes 2.
  - `TestTimedOutWorkflowIsRecreated`: same with Timeout and reason `WorkflowTimedOut`.
  - `TestRetryLimitStopsRecreating`: attempts=3, max=3, Failed → Workflow kept, reconcile returns nil,
    `Provisioned=False/ProvisioningRetryLimitReached`.
  - `TestUnsetAttemptsCountAsOne`: attempts=0 with max=1 and a Failed Workflow → retry limit reached (upgrade path).
  - `TestProvisionedMachineIsNeverRetried`: Hardware has the provisioned annotation and the Workflow is Failed →
    nothing deleted.
  - Conversion: `TestProvisioningAttemptsSurviveRoundTrip`.
- [ ] **Step 2: Run** `go test ./controller/machine/ ./api/... -run 'Workflow.*Recreated|RetryLimit|UnsetAttempts|NeverRetried|ProvisioningAttempts' -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement.** Increment `status.provisioningAttempts` when `ensureWorkflow` creates a Workflow. In the
  Failed/Timeout branches call `retryProvisioning`: attempts := max(status.provisioningAttempts, 1); if attempts <
  limit, remove the Workflow, the machine's Tasks (`removeTasks(nil)`) and Template (`removeTemplate`), then return
  nil; otherwise set `ProvisioningRetryLimitReached` and return nil. Wire the flag through `config` into the reconciler
  and the scope. `make generate`.
- [ ] **Step 4: Run** Step 2 and the task test command. Expected: PASS.
- [ ] **Step 5: Commit** `feat(machine): recreate a failed Workflow up to --max-provisioning-attempts`.

### Task 4: Failure domains (spec A4)

**Files:** Modify `api/v1beta2/tinkerbellcluster.go`, `api/v1beta2/tinkerbellmachine.go`, `api/v1beta1/conversion.go`,
`controller/cluster/tinkerbellcluster.go`, `controller/machine/hardware.go`, `controller/machine/scope.go`; tests in
`controller/cluster/tinkerbellcluster_test.go`, `controller/machine/hardware_test.go`, `api/v1beta1/conversion_test.go`.

**Interfaces:**
- Produces: `TinkerbellClusterSpec.FailureDomains []clusterv1.FailureDomain` (`+listType=map`, `+listMapKey=name`,
  MaxItems 64); `TinkerbellClusterStatus.FailureDomains []clusterv1.FailureDomain`;
  `TinkerbellMachineStatus.FailureDomain string` (MaxLength 256);
  `FailureDomainLabel = "infrastructure.cluster.x-k8s.io/failure-domain"` in `controller/machine`.

- [ ] **Step 1: Write failing tests:**
  - `TestClusterReportsFailureDomains` (cluster controller): spec domains appear in status after reconcile.
  - `TestHardwareForMachineHonoursFailureDomain`: Hardware labelled `a` and `b`; Machine `spec.failureDomain: b`
    selects the `b` one, also with a required affinity term that matches both.
  - `TestNoHardwareInFailureDomain`: only `a` Hardware free and Machine wants `b` → `ErrNoHardwareAvailable`, and the
    `HardwareSelected` message names `b`.
  - `TestMachineReportsHardwareFailureDomain`: claimed Hardware labelled `a`, Machine without a domain →
    `status.failureDomain == "a"`.
  - Conversion round trip for all three fields.
- [ ] **Step 2: Run** `go test ./controller/... ./api/... -run 'FailureDomain' -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement.** Cluster controller deep-copies spec domains to status before its patch. `hardwareForMachine`
  appends `{Key: FailureDomainLabel, Operator: In, Values: [domain]}` to every required term when
  `scope.machine.Spec.FailureDomain != ""` (scope.machine may be nil in tests: treat as no domain). After
  `ensureHardware`, set `status.failureDomain` from the label. `make generate`.
- [ ] **Step 4: Run** Step 2 and the task test command. Expected: PASS.
- [ ] **Step 5: Commit** `feat: failure domains from TinkerbellCluster and Hardware labels`.

### Task 5: Metrics (spec A5)

**Files:** Create `controller/metrics/metrics.go`, `controller/metrics/metrics_test.go`; modify `controller/machine/scope.go`,
`controller/machine/hardware.go`.

**Interfaces:**
- Produces (package `controller/metrics`): `HardwareClaims prometheus.Counter`, `Workflows *prometheus.CounterVec`
  (label `result`), `ProvisioningRetries prometheus.Counter`, `ProvisioningDuration prometheus.Histogram`,
  `Remediations *prometheus.CounterVec` (label `result`), `Deprovisions *prometheus.CounterVec` (label `result`), all
  registered with `sigs.k8s.io/controller-runtime/pkg/metrics.Registry` in `init`, names as in spec A5.

- [ ] **Step 1: Write failing test** `TestMetricsAreRegistered` (gather the registry, expect every name) and extend
  Task 3's `TestFailedWorkflowIsRecreated` to assert `ProvisioningRetries` and `Workflows{result="failed"}` grew by one
  (`prometheus/testutil.ToFloat64`).
- [ ] **Step 2: Run** `go test ./controller/... -run 'Metrics|WorkflowIsRecreated' -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement** the collectors and increment them at the claim patch, each terminal Workflow state, each
  retry; observe the duration on success from the `HardwareSelected` condition's `LastTransitionTime`.
- [ ] **Step 4: Run** Step 2 and the task test command. Expected: PASS.
- [ ] **Step 5: Commit** `feat: Prometheus metrics for claims, Workflows and provisioning duration`.

### Task 6: Cluster cache and Node label sync (spec A6)

**Files:** Modify `main.go`, `api/v1beta2/tinkerbellcluster.go`, `api/v1beta1/conversion.go`,
`webhooks/tinkerbellcluster_webhook.go`, `controller/machine/tinkerbellmachine.go`, `controller/machine/scope.go`;
create `controller/machine/labelsync.go`, `controller/machine/labelsync_test.go`; tests for webhook and conversion.

**Interfaces:**
- Produces: `TinkerbellClusterSpec.NodeLabelSync *NodeLabelSync`, `NodeLabelSync{Prefixes []string}` (MinItems 1,
  MaxItems 16); `SyncedLabelsAnnotation = "capt.tinkerbell.org/synced-labels"`;
  `func syncNodeLabels(ctx context.Context, c client.Client, nodeName string, hwLabels map[string]string, prefixes []string) error`;
  `TinkerbellMachineReconciler.ClusterCache clustercache.ClusterCache` (nil disables label sync);
  `func validateLabelSyncPrefixes(prefixes []string) field.ErrorList` in `webhooks`.

- [ ] **Step 1: Write failing tests:**
  - `labelsync_test.go`: `TestSyncNodeLabelsAddsMatchingLabels`, `TestSyncNodeLabelsRemovesOnlyLabelsItWrote` (a
    Node label with a synced prefix that CAPT did not write survives), `TestSyncNodeLabelsNoopPatch` (no Update when
    nothing differs, assert via an interceptor counting writes).
  - Webhook: `kubernetes.io/`, `node.kubernetes.io/`, `k8s.io/` and `capt.tinkerbell.org/` rejected;
    `topology.kubernetes.io/` and `example.com/` accepted.
  - Conversion round trip of `nodeLabelSync`.
- [ ] **Step 2: Run** `go test ./controller/machine/ ./webhooks/ ./api/... -run 'NodeLabels|LabelSync' -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement.** `main.go` sets up `clustercache.SetupWithManager` the way Cluster API's own `main.go`
  does for KCP (secret-only caching client), passes it to the machine reconciler. In `reconcile`, for a provisioned
  machine whose cluster has `nodeLabelSync` and whose Machine has `status.nodeRef`, get the workload client from the
  cache (`clustercache.ErrClusterNotConnected`: log and requeue after 1 minute, not an error) and call
  `syncNodeLabels`. `make generate`.
- [ ] **Step 4: Run** Step 2 and the task test command. Expected: PASS.
- [ ] **Step 5: Commit** `feat: copy Hardware labels to Nodes by prefix (nodeLabelSync)`.

### Task 7: Reboot-first remediation (spec A7)

**Files:** Create `api/v1beta2/tinkerbellremediation.go`, `api/v1beta2/tinkerbellremediationtemplate.go`,
`pkg/bmcjob/bmcjob.go` (+test), `controller/remediation/remediation.go`, `controller/remediation/remediation_test.go`;
modify `controller/machine/bmc.go`, `controller/machine/inplace_recovery.go` (use `pkg/bmcjob`), `main.go`,
`config/crd/kustomization.yaml`, `config/rbac` (generated), docs in Task 9.

**Interfaces:**
- Produces: kinds `TinkerbellRemediation`, `TinkerbellRemediationTemplate` (v1beta2 only, storage) with the spec A7
  types and constants `RemediationTypeReboot = "Reboot"`, phases `RemediationPhaseRunning|Waiting|Escalated`;
  status field `OutOfServiceTaintAdded bool`; finalizer `RemediationFinalizer =
  "infrastructure.cluster.x-k8s.io/tinkerbellremediation"`;
  `pkg/bmcjob.New(name, namespace string, hardware types.NamespacedName, ops ...rufiov2.Operations) *rufiov2.Job`,
  `bmcjob.Power(action rufiov2.PowerAction) rufiov2.Operations`, `bmcjob.Completed(*rufiov2.Job) (done, failed bool)`;
  `remediation.Reconciler{Client, TinkerbellClient client.Client; ClusterCache clustercache.ClusterCache; Now func() time.Time}`.
- Consumes: Task 6 cluster cache; Task 5 `Remediations` counter.

- [ ] **Step 1: Write failing tests** in `remediation_test.go` (fake clients, fixed clock, `Now` injected):
  - `TestRemediationEscalatesWithoutBMC`: Machine's OwnerRemediated condition False (v1beta2 and v1beta1), phase
    Escalated, no Job.
  - `TestRemediationPowersOffThenOn`: first reconcile creates `<m>-remediation-0` with HardOff; Job completed → Node
    gets `node.kubernetes.io/out-of-service:NoExecute`, `OutOfServiceTaintAdded`, and `<m>-remediation-0-on` with On;
    that completed → phase Waiting, `lastRemediated` set.
  - `TestRemediationSkipsTaintWhenClusterUnreachable`: cache returns `ErrClusterNotConnected` → power on still issued.
  - `TestRemediationRetriesAfterTimeout` (retryLimit 2) and `TestRemediationEscalatesAfterLastRetry` (retryLimit 1).
  - `TestRemediationDeletionRemovesTaint`: deleting the object removes the taint and the finalizer.
  - `TestRemediationWaitsWhilePaused`.
  - `pkg/bmcjob` test of `Completed` for Completed/Failed/running Jobs; existing `bmc_test.go` and
    `inplace_recovery_test.go` still pass after the refactor.
- [ ] **Step 2: Run** `go test ./controller/remediation/ ./pkg/bmcjob/ ./controller/machine/ -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement** per spec A7. The controller polls (RequeueAfter 15s) while Running or Waiting instead of
  watching Jobs, so it works the same with a remote Tinkerbell. Jobs carry the machine ownership labels. Escalation
  patches the Machine with a patch helper owning only the OwnerRemediated conditions. Add RBAC markers
  (tinkerbellremediations, /status, /finalizers; machines/status patch) and the CRDs to the kustomization. `make generate`.
- [ ] **Step 4: Run** Step 2 and the task test command. Expected: PASS.
- [ ] **Step 5: Commit** `feat: TinkerbellRemediation, a BMC power cycle before replacing an unhealthy machine`.

### Task 8: Deprovision Tasks (spec A8)

**Files:** Modify `api/v1beta2/types.go` or `tinkerbellmachine.go` (types), `api/v1beta1/conversion.go`,
`webhooks/tasks.go` and the machine/template webhooks, `controller/machine/tasks.go`, `controller/machine/scope.go`;
create `controller/machine/deprovision.go`, `controller/machine/deprovision_test.go`.

**Interfaces:**
- Produces: `TinkerbellMachineConfig.Deprovision *Deprovision`, `Deprovision{Tasks []MachineTask; TimeoutSeconds int32}`
  (defaults and bounds per spec); `func (scope *machineReconcileScope) reconcileDeprovision(hw *tinkv2.Hardware) (done bool, err error)`;
  generalised `createTaskWorkflow(hw, tasks, origin, opts workflowOptions)` where
  `workflowOptions{Name, TaskPrefix string; TimeoutSeconds int64; WithReferences bool}`.
- Consumes: Task 2 `HardwareDeprovisionFailedAnnotation`; Task 1 `Deleting` reasons; Task 5 `Deprovisions`.

- [ ] **Step 1: Write failing tests** in `deprovision_test.go`:
  - `TestDeprovisionRunsTasksBeforePowerOff`: provisioned Hardware with BMC and `deprovision.tasks` → Workflow
    `<m>-deprovision` with inline Task `<m>-deprovision-wipe`, user data already cleared, no power-off Job yet.
  - `TestDeprovisionSuccessContinuesDeletion`: deprovision Workflow Success → its Workflow and Tasks removed, power-off
    Job created, then release as before.
  - `TestDeprovisionFailureQuarantinesHardware`: Failed → Hardware gets `hardware.tinkerbell.org/capt-deprovision-failed`,
    a Warning event, deletion continues.
  - `TestDeprovisionSkippedWithoutBMC` and `TestDeprovisionSkippedWhenNeverProvisioned`: no Workflow, deletion continues.
  - Webhook: inline deprovision Task with `references` rejected; conversion round trip of `deprovision`.
  - Existing provisioning tests unchanged by the `createTaskWorkflow` generalisation.
- [ ] **Step 2: Run** `go test ./controller/machine/ ./webhooks/ ./api/... -run 'Deprovision' -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement** per spec A8. The provisioning path calls `createTaskWorkflow` with the machine name, empty
  prefix, no timeout and references; deprovision uses `<m>-deprovision`, prefix `deprovision-`, `timeoutSeconds`, no
  references. `make generate`.
- [ ] **Step 4: Run** Step 2 and the task test command. Expected: PASS.
- [ ] **Step 5: Commit** `feat(machine): run deprovision Tasks before releasing Hardware`.

### Task 9: Documentation and full verification

**Files:** Create `docs/FAILURE-DOMAINS.md`, `docs/REMEDIATION.md`, `docs/DEPROVISIONING.md`; modify `README.md`
(feature list and links), `docs/IPAM.md` only if touched behaviour changed.

- [ ] **Step 1:** Write the three documents: user-facing YAML examples (TinkerbellCluster `failureDomains` with
  labelled Hardware; MachineHealthCheck `remediation.templateRef` with a TinkerbellRemediationTemplate and the
  worker-vs-control-plane guidance; `deprovision.tasks` with a wipe Task using a stock image and the CABPT
  `resetOnDelete` alternative), the `--max-provisioning-attempts` flag, `nodeLabelSync`, the quarantine annotations
  and how to clear them, and the metrics list.
- [ ] **Step 2: Run** `make generate && git diff --exit-code` (generated files committed),
  `go test ./... -count=1`, `go vet ./...`, `GOTOOLCHAIN=go1.26.8 make lint`. Expected: all clean except tests that
  need envtest binaries, which must be reported by name if they cannot run.
- [ ] **Step 3: Commit** `docs: failure domains, remediation and deprovisioning`.
