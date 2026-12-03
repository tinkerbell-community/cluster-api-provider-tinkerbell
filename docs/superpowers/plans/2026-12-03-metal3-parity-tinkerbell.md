# Metal3 parity in the Tinkerbell fork: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or
> superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Fix the agent's Action timeout and retries, let Rufio verify BMC certificates, add reboot requests and a
Healthy condition to Hardware, and correct the stale docs.

**Architecture:** Changes stay inside the components that own each behaviour: the agent and server for B1/B2, Rufio's
client factory and Hardware reconciler for B3–B5. The api module gains one condition constant (B5).

**Tech Stack:** Go 1.26, controller-runtime, bmclib (fork), buf with local protoc-gen-go v1.36.12.

**Spec:** CAPT repository, `docs/superpowers/specs/2026-12-03-metal3-parity-design.md`, sections B1–B6.

## Global Constraints

- Worktree `/home/appkins/src/tinkerbell-community/tinkerbell.metal3`, branch `feat/metal3-parity` from `v0.28.8`. The
  main checkout `/home/appkins/src/tinkerbell-community/tinkerbell` is shared with another session: never run git
  commands that change its state.
- No push, tag or release.
- `api/` is a separate module, used through `replace github.com/tinkerbell/tinkerbell/api => ./api`.
- Task test command: `go test ./<changed packages>/... -count=1`; final: `go test ./... -count=1`, `(cd api && go test ./...)`,
  `go vet ./...`, and the repo's lint target if it runs locally.
- Default behaviour may change only where today's behaviour is a defect nobody can depend on (B1, B2). B3 is off by
  default.

## Review Focus

1. Old agent with new server and new agent with old server (B2): both must still run each Action once.
2. An Action with `timeoutSeconds` set keeps its deadline across retries (B1/B2).
3. TLS verification on with a BMC whose connection has `insecureTLS: true`: unchanged behaviour.
4. A reboot annotation on Hardware without a BMC, and a reboot requested twice before the first Job finishes.
5. Inventory without any component health: no `Healthy=False`.

---

### Task 1: An Action without a timeout runs without a deadline (spec B1)

**Files:** `tink/agent/agent.go`; test `tink/agent/agent_test.go` (or the existing agent test file).
- [ ] Failing test `TestActionWithoutTimeoutIsNotCancelled`: a fake runtime executor that blocks 50 ms and checks
  `ctx.Err()`; an Action with `TimeoutSeconds: 0` reports success. Also `TestActionTimeoutStillApplies`: `TimeoutSeconds: 1`
  with a 2 s executor reports timeout.
- [ ] Implement: `TimeoutSeconds <= 0` → `context.WithCancel`, else `context.WithTimeout` as today.
- [ ] Commit `fix(agent): an Action without timeoutSeconds is not timed out at once`.

### Task 2: Carry Action retries to the agent (spec B2)

**Files:** `pkg/proto/get_action_response.proto` (+ regenerated `.pb.go`), `tink/server/internal/grpc/grpc.go`,
`tink/agent/internal/transport/grpc/grpc.go`; tests next to both.
- [ ] Failing tests: server `TestGetActionSendsRetries` (an Action with `retries: 3` is served with `Retries == 3`);
  transport `TestReadCarriesRetries` (a response with retries 3 becomes `spec.Action.Retries == 3`; absent → 0).
- [ ] Add `int64 retries = 13;` with a doc comment; regenerate with `buf generate` using a local-plugin template (same
  `managed` block as `buf.gen.yaml`, `local: protoc-gen-go`), committing only the changed `.pb.go`.
- [ ] Set it on the server from the Action's retries; read it in the transport instead of `Retries: 0`.
- [ ] Commit `feat: carry an Action's retries to the agent`.

### Task 3: Optional BMC TLS verification (spec B3)

**Files:** `rufio/internal/controller/client.go`, `rufio/internal/controller/kube.go`, `rufio/internal/controller/controller.go`,
`rufio/rufio.go` (Config), `cmd/tinkerbell/flag/rufio.go`, `cmd/tinkerbell/cmd.go` if flags are wired there, Helm chart
values/templates for the two flags; tests in `rufio/internal/controller/client_test.go`.
- **Interfaces:** `type TLSVerification struct{ Enabled bool; RootCAs *x509.CertPool }`;
  `NewClientFunc(timeout time.Duration, tls TLSVerification) ClientFunc`; `BMCOptions` gains unexported `insecureTLS bool`
  set by `bmcCredentials` from `conn.InsecureTLS`; `func (b BMCOptions) tlsOptions(tls TLSVerification) []bmclib.Option`.
  Flags `--rufio-verify-bmc-tls` (bool) and `--rufio-bmc-ca-file` (path); Config fields `VerifyBMCTLS`, `BMCCAFile`.
- [ ] Failing tests: `tlsOptions` returns `WithSecureTLS` only when enabled and `insecureTLS` is false; a CA file is
  added to the system pool; with verification disabled and `insecureTLS` false, a warning is logged once per host
  (count log lines through a test logger).
- [ ] Implement; load the CA file once at startup (startup fails on an unreadable file).
- [ ] Commit `feat(rufio): verify BMC certificates when --rufio-verify-bmc-tls is set`.

### Task 4: Reboot requests on Hardware (spec B4)

**Files:** `rufio/internal/controller/hardware.go`; test in `rufio/internal/controller/hardware_test.go`.
- **Interfaces:** `RebootAnnotation = "bmc.tinkerbell.org/reboot"`; `func (r *HardwareReconciler) reconcileReboot(ctx, hw) error`.
- [ ] Failing tests: `hard` (or empty) → a Job `<hw>-reboot-<unix>` referencing the Hardware with `[off, on]`, annotation
  removed; `soft` → `[soft, on]`; invalid value → Warning event, annotation removed, no Job; Hardware without BMC → event,
  annotation removed; the event filter lets an added annotation through.
- [ ] Implement before the poll in `Reconcile`; the annotation is removed with a merge patch of metadata only.
- [ ] Commit `feat(rufio): reboot Hardware on the bmc.tinkerbell.org/reboot annotation`.

### Task 5: Healthy condition from BMC component health (spec B5)

**Files:** `api/v1alpha2/tinkerbell/bmc/bmc.go` (`ConditionTypeHealthy = "Healthy"`), `rufio/internal/controller/hardware.go`,
new `rufio/internal/controller/health.go`; tests.
- **Interfaces:** `func componentHealth(oob *inventory.Attributes) (status bmc.ConditionStatus, message string, ok bool)`
  walking every `status.health` in the out-of-band attributes (JSON walk, so new component kinds are covered).
- [ ] Failing tests: all `OK` → True; one `Warning` and one `Critical` → False naming both; no health anywhere → Unknown;
  no out-of-band inventory → condition absent; `withoutBMCConditions` drops `Healthy` too.
- [ ] Implement: set during `poll` from the Hardware's stored out-of-band attributes.
- [ ] Commit `feat(rufio): a Healthy condition on Hardware from BMC component health`.

### Task 6: Docs (spec B6)

**Files:** `docs/technical/v1alpha2/templating.md`, `docs/technical/v1alpha2/hardware.yaml`, `docs/technical/v1alpha2/workflow.yaml`,
Rufio docs under `docs/technical/rufio/` (TLS flags, reboot annotation, Healthy condition), the Action field docs that
describe `retries` and `timeoutSeconds`, Helm chart README for the new values.
- [ ] `.hardware.spec.attributes.arch` → `.hardware.spec.arch`; `tinkerbell.org/disabled` described as a reason on
  Workflows and a maintenance marker on Hardware that CAPT honours, not acted on by Tinkerbell itself; retries and
  `timeoutSeconds: 0` semantics; the two Rufio flags and the upgrade note; the reboot annotation; the Healthy condition.
- [ ] Final verification commands from Global Constraints; commit `docs: Action retries and timeouts, BMC TLS, reboot and health`.
