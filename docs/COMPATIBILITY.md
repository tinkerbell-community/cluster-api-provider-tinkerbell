# Compatibility

This document describes the version compatibility between CAPT (Cluster API Provider Tinkerbell) and Cluster API (CAPI),
and between CAPT and Tinkerbell.

## Tinkerbell

CAPT requires Tinkerbell from [tinkerbell-community](https://github.com/tinkerbell-community/tinkerbell)
**v0.27.0 or later**. It reads and writes Hardware, Workflows, Tasks and bmc Jobs as
`tinkerbell.org/v1alpha2` and `bmc.tinkerbell.org/v1alpha2`, which Tinkerbell stores from v0.27.0 on.
Earlier CAPT releases use the deprecated `v1alpha1` kinds; Tinkerbell v0.27 still serves those
through its conversion webhook, so upgrade Tinkerbell first, then CAPT. From Tinkerbell v0.26 or
earlier, upgrade straight to v0.28.2 or later: v0.27.0 to v0.28.1 cannot finish moving the stored
objects to `v1alpha2` in place and restart until replaced (see the
[v0.28.2 release notes](https://github.com/tinkerbell-community/tinkerbell/releases/tag/v0.28.2)).

Tinkerbell v0.28.0 stores Workflow states by name (`Pending`, ...) instead of as numbers. CAPT
v0.9.0 cannot read those; CAPT v0.9.1 reads both. With Tinkerbell v0.28.0 or later, use CAPT
v0.9.1 or later, and upgrade CAPT first.

Tinkerbell can remove the CRDs of the kinds that only exist in `v1alpha1`, Template among them
(`--enable-deprecated-crd-removal`, off by default). CAPT v0.9.1 and earlier can neither provision
nor delete machines without the Template CRD. CAPT v0.9.2 works without it, but a template that
does not convert to `v1alpha2` Tasks, and a `templateRef`, need a Template: without the CRD,
creating the Workflow fails (`tinkerbell no longer serves v1alpha1 Templates`). Upgrade CAPT to
v0.9.2, and make sure every machine's template is inline and converts, before turning removal on.
Machines provisioned from `tasks` never need the Template CRD.

| CAPT | Tinkerbell (tinkerbell-community) |
| ---- | --------------------------------- |
| v0.14.0 | v0.29.0 or later, as v0.13.0. Built against Cluster API v1.15; see [What Changed in v0.14.x](#what-changed-in-v014x-cluster-api-v115) |
| v0.13.1 | v0.29.0 or later, as v0.13.0. Lets the manager patch bmc Jobs, without which a paused machine that owns one could not be moved |
| v0.13.0 | v0.29.0 or later, as v0.12.0. Adds machine pools, failure domains, `TinkerbellRemediation`, `deprovision`, provisioning retries and `reuseInstalledImage`. Remediation and deprovisioning rely on v0.29.0's one Job at a time per BMC and one Workflow at a time per Hardware |
| v0.12.0 | v0.29.0 or later, and nothing earlier: v0.29.0 reshaped `v1alpha2` to upstream's types (Workflow `spec.tasks[].target`, Hardware `spec.agent`, `Succeeded` condition); built against API module v0.29.0. Upgrade with CAPT scaled to zero: Tinkerbell v0.29.0 first (its startup migration rewrites stored objects), then CAPT v0.12.0. `references` need the Hardware in the machine's namespace, and referenced Tasks the Workflow's |
| v0.11.0 | v0.27.0 or later (tested with v0.28.6); adds `references` and `vars`, whose references need a Tinkerbell allow rule and read access to the kinds they name |
| v0.10.1 | v0.27.0 or later (tested with v0.28.7); same as v0.10.0, built against API module v0.28.1, whose conversion takes `dhcp.uefi` from `spec.bmc.bootMode` as Tinkerbell v0.28.7 does |
| v0.10.0 | v0.27.0 or later (tested with v0.28.6); adds `tasks`, which needs Tinkerbell's `v1alpha2` Task CRD |
| v0.9.2 | v0.27.0 or later; needed for a Tinkerbell without the Template CRD |
| v0.9.1 | v0.27.0 or later |
| v0.9.0 | v0.27.x |
| v0.8.x and earlier | any release that serves `v1alpha1` (v0.27 and v0.28 do) |

CAPT builds against the
fork's API module (`github.com/tinkerbell-community/tinkerbell/api`, replacing
`github.com/tinkerbell/tinkerbell/api`, at the version CAPT's `go.mod` names) and uses its
`conversion` package, so it maps the two versions exactly as Tinkerbell's conversion webhook
does.

CAPT's own API module (`github.com/tinkerbell/cluster-api-provider-tinkerbell/api`) keeps its
own copies of the `v1alpha2` Task and boot option types `tasks` was written with (see below), and
embeds the fork's `v1alpha1` customboot actions in `spec.bootOptions`, through the same
`replace`. Upstream's `v1alpha1` actions lack the fork's `networkBootConfig` and `secureBoot`.
Go's `replace` directives only apply in the module being built, so a Go project that imports
CAPT's API must add it too, at the version CAPT's `go.mod` names (v0.29.0 for CAPT v0.12 and v0.13):

```
replace github.com/tinkerbell/tinkerbell/api => github.com/tinkerbell-community/tinkerbell/api v0.29.0
```

| Object | API version | What CAPT does with it |
|---|---|---|
| `Hardware` | `tinkerbell.org/v1alpha2` | Selects and claims it (labels, finalizer), writes `spec.instance.userData`, `spec.agent.id` (see below), the IPAM address, and the provisioned annotation, all as merge patches of those fields only |
| `Workflow` | `tinkerbell.org/v1alpha2` | Creates one per machine, every task targeting the machine's Hardware; follows its `Succeeded` condition (`TimedOut` is a timeout, any other `False` a failure) |
| `Task` | `tinkerbell.org/v1alpha2` | Creates the Tasks of a machine's inline `tasks` entries, `<machine>-<name>`, or of its template's tasks, `<machine>-<task>`; reads, and never changes, the Tasks `taskRef` entries and the `capt-task-refs` annotation name |
| `Template` | `tinkerbell.org/v1alpha1` | Only for the deprecated sources: reads the Templates `templateRef` and the template override annotation name; creates the machine's Template for a Workflow in compatibility mode. Not needed for `tasks` or an inline template that converts, so CAPT works when Tinkerbell has removed the Template CRD |
| `Job` | `bmc.tinkerbell.org/v1alpha2` | Creates power off (deletion) and power cycle (in-place recovery) Jobs that reference the Hardware |

`TinkerbellMachine` and `TinkerbellCluster` (and their templates) have `tasks`: `v1alpha2` Tasks,
inline or by reference, each with optional `v1alpha2` boot options, which CAPT runs in a native
Workflow (see [Customize the provisioning template](QUICK-START.md#customize-the-provisioning-template)).
Their fields keep the shape of the fork's earlier `v1alpha2` (v0.28): CAPT's CRDs do not change
with Tinkerbell's, and CAPT converts each entry when it creates the Workflow:

- **Inline Tasks:** template paths of the earlier shape are rewritten to the current one with
  Tinkerbell's own rewriter (`.workflow.spec.globals.templateMap.x` becomes
  `.workflow.spec.vars.x`, `.hardware.spec.instance.userdata` becomes
  `.hardware.spec.instance.userData`, also through `dig`, and so on). A path it cannot rewrite
  is left as it is and reported in a `TaskTemplatePathsNotRewritten` event. `retries` and
  `background` keep their meaning.
- **Boot options:** `toggleNetboot` becomes the `EnabledDuringTask` netboot policy, `isoboot`
  and `customboot` the matching boot methods. A customboot operation Tinkerbell has no
  operation for is refused; a power `status` does nothing and is dropped.
- **Task names:** each entry's `name` becomes the Workflow task's name, lower-cased and made a
  unique DNS label.
- **Referenced Tasks** (`taskRef` and the `capt-task-refs` annotation) are Tinkerbell objects,
  written in Tinkerbell's current shape, and are run as they are. They must be in the
  Workflow's namespace (the Hardware's): one outside it is refused with a
  `TaskOutsideNamespace` event.
`templateInline`, `templateRef` and the template override annotation are deprecated but keep
working unchanged: the template is a `v1alpha1` Template definition, and `spec.bootOptions` keep
their `v1alpha1` boot mode and customboot actions, which CAPT converts to `v1alpha2` itself.

### Workflows: native or v1alpha1 compatibility mode

A machine provisioned from `tasks` always gets a native Workflow: CAPT creates its inline Tasks
and a Workflow that runs the entries in order, with no conversion involved.

For the deprecated template sources, CAPT builds the `v1alpha1` Workflow it has always created
(the machine's Template, its Hardware, `device_1`, the boot options) and converts it to `v1alpha2`
with Tinkerbell's conversion. Then:

- If the template converts to `v1alpha2` Tasks and the Workflow can run them, CAPT creates the
  Tasks and a Workflow that runs them, and no Template. This is what Tinkerbell itself does to a
  `v1alpha1` Workflow whose Template converts.
- Otherwise CAPT creates the machine's Template and the converted Workflow, which Tinkerbell runs
  in `v1alpha1` compatibility mode, rendering the Template exactly as before. The Workflow's
  `capt.tinkerbell.org/v1alpha1-compatibility` annotation and an event on the `TinkerbellMachine`
  say why: the template's structure depends on templating (`range`, `if`, `toYaml`, ...) or it
  uses data with no `v1alpha2` equivalent (such as `.Hardware.Interfaces`), it has several tasks (CAPT's Workflow
  always has boot options, which `v1alpha2` applies per task), its customboot actions are
  templated, a Task of the same name already exists, or the machine's Template already exists
  (a machine an earlier CAPT started).

Either way a `v1alpha1` client reads back the Workflow CAPT created before (the deprecated `iso`
boot mode reads back as `isoboot`). Deleting a machine removes its Workflow, Tasks and Template.
See [How CAPT runs the template](QUICK-START.md#how-capt-runs-the-template).

### Hardware fields CAPT uses

| v1alpha1 | v1alpha2 |
|---|---|
| `spec.disks[].device` | `spec.storageDevices[].name` |
| `spec.userData` | `spec.instance.userData` |
| `spec.metadata.instance.id` (`device_1`, ISO URL, the Agent the Workflow runs on) | `spec.instance.lookupID`, or `spec.agent.id` when it is empty |
| `spec.interfaces[0]` (node address, IPAM interface) | the primary interface: for Hardware created through `v1alpha1` its first interface with a MAC, otherwise the one `spec.agent.id` names, otherwise the lowest MAC |
| `spec.interfaces[].dhcp.ip` `address`, `netmask`, `gateway` | `spec.networkInterfaces[<mac>].ipam.ipv4` (or `ipv6`) `address`, `prefix`, `gateway` |
| `spec.bmcRef` | `spec.bmc` (its `host`), or for Hardware created through `v1alpha1` the `bmcRef` its conversion annotation keeps |

A Workflow task targeting a Hardware runs on that Hardware's `spec.agent.id`. Before it creates
the Workflow, CAPT sets `spec.agent.id` to the Agent ID above when they differ, as a merge patch
of that field alone, so the Workflow runs on the Agent the machine's `device_1` names, as it did
before. When it replaces an existing value it records a `HardwareAgentChanged` warning.

CAPT does not read any other `metadata.instance` field, and does not toggle netboot itself
(Tinkerbell does, from the Workflow's boot options). Hardware created through `v1alpha1` keeps
its `conversion.tinkerbell.org/v1alpha1` annotation, and with it every `v1alpha1`-only field,
across CAPT's writes.

### RBAC

On the Tinkerbell cluster CAPT needs, in addition to what earlier releases needed, `tasks`
(`tinkerbell.org`): get, list, watch, create, update, patch, delete. On the management cluster it
records events. See [REMOTE-TINKERBELL-KUBECONFIG.md](REMOTE-TINKERBELL-KUBECONFIG.md) for an
external Tinkerbell cluster.

A machine's `references` need no CAPT permissions. Tinkerbell reads the objects they name, so
it needs an allow rule and read access to their kinds (see
[Read the machine's objects from Tasks](QUICK-START.md#read-the-machines-objects-from-tasks)).

## Version Matrix

| CAPT Version | CAPI Contract | CAPI Version | API Group Versions | Kubernetes | Go  |
|---|---|---|---|---|---|
| v0.14.x | v1beta2 | >= v1.12.x, built against v1.15.x | `v1beta2` (storage) + `v1beta1` (served, deprecated) | v1.35+ | 1.26+ |
| v0.7.x | v1beta2 | >= v1.12.x | `v1beta2` (storage) + `v1beta1` (served) | v1.35+ | 1.25+ |
| v0.5.x - v0.6.x | v1beta1 | v1.6.x - v1.10.x | `infrastructure.cluster.x-k8s.io/v1beta1` | v1.29 - v1.34 | 1.22 - 1.24 |
| v0.3.x - v0.4.x | v1beta1 | v1.3.x - v1.5.x | `infrastructure.cluster.x-k8s.io/v1beta1` | v1.22 - v1.28 | 1.19 - 1.21 |

## API Version Conversion

CAPT v0.7.x introduces `infrastructure.cluster.x-k8s.io/v1beta2` as the new
storage (hub) API version. The previous `v1beta1` version remains served for
backward compatibility. CRD conversion webhooks handle automatic bi-directional
conversion between versions.

- **v1beta2** — The hub (storage) version. New fields like `tasks`, `references`, `vars`, `reuseInstalledImage`,
  `templateInline`, `templateRef`, and `TinkerbellMachineConfig` live here. All resources are
  stored as v1beta2 in etcd.
- **v1beta1** — The spoke (served) version. Existing v1beta1 manifests and
  clients continue to work. Resources are converted on the fly by the webhook.

### Conversion Details

| v1beta1 Field | v1beta2 Field | Notes |
|---|---|---|
| `templateOverride` | `templateInline` | Renamed |
| `templateOverrideRef` | `templateRef` | Renamed, uses `ObjectRef` |
| *(none)* | `tasks` | v1beta2-only; kept in a conversion annotation, so a v1beta1 round trip preserves it |
| `status.instanceStatus` | `status.state` | Renamed, same underlying type |
| `imageLookup*` fields | *(removed)* | Dropped during up-conversion; not round-trippable |
| `TinkerbellMachineSpec` (in templates) | `TinkerbellMachineConfig` | `hardwareName`/`providerID` excluded from templates |
| *(none)* | `addressFromPool` | v1beta2-only; preserved across a v1beta1 round-trip through the conversion annotation. See [IPAM.md](IPAM.md) |

The conversion functions are plain exported functions in the `api/v1beta1`
package (e.g. `ConvertClusterToHub`, `ConvertClusterFromHub`). The conversion
webhook registration uses controller-runtime's registry-based mechanism in the
main module, keeping the API module free of controller-runtime dependencies.

## Contract vs API Version

These are independent concepts:

- **Contract version** (`v1beta2`): Defines the behavior and status fields CAPI expects from an infrastructure provider (e.g. `Initialization.Provisioned` status, typed webhook interfaces).
- **API group version** (`v1beta2`): The Kubernetes API version used in CRD definitions and manifests. This is the version used in `apiVersion:` fields of YAML resources.

The CRD labels map contract versions to API versions:

```yaml
# config/crd/kustomization.yaml
labels:
  - pairs:
      cluster.x-k8s.io/v1beta2: v1beta2  # v1beta2 contract → v1beta2 API version
```

The label **key** is the contract version, the label **value** is the CRD API version that CAPI should use when accessing this provider's resources.
A label may only name versions the CRD serves, so `cluster.x-k8s.io/v1beta1: v1beta1` is on
TinkerbellCluster, TinkerbellMachine and TinkerbellMachineTemplate alone: the other kinds have never
had a `v1beta1` version. Up to v0.13 every CRD carried it. `make verify` checks the labels of the
rendered CRDs.

## What Changed in v0.14.x (Cluster API v1.15)

CAPT v0.14 is built against Cluster API v1.15 and adopts what Cluster API asks of providers since
v1.12.

### Stored objects are migrated by CAPT

`clusterctl upgrade` stopped rewriting a provider's stored objects in Cluster API v1.13 and left it to
the provider. CAPT now runs Cluster API's CRD migrator for its own CRDs:

- After a CRD's storage version changes, every object of the CRD is rewritten so that etcd holds it in
  the new version, and the CRD's `status.storedVersions` is reduced to that version. This is what lets
  a later release remove `v1beta1`: TinkerbellClusters, TinkerbellMachines and
  TinkerbellMachineTemplates created before v0.7 are still stored as `v1beta1` until then.
- Managed fields entries of versions that are no longer served are removed, which would otherwise make
  server-side apply fail.
- Each CRD is looked at once per change of the CRD; the migrator records the generation it has seen in
  the CRD annotation `crd-migration.cluster.x-k8s.io/observed-generation`.

The manager needs to read all CustomResourceDefinitions and to patch its own eight, which its
ClusterRole now allows. `--skip-crd-migration-phases` turns either phase off
(`StorageVersionMigration`, `CleanupManagedFields`).

### Permissions

- With the `OwnerReferencesPermissionEnforcement` admission plugin, setting an owner reference that
  blocks the owner's deletion needs `update` on the owner's `finalizers` subresource. The manager now
  has it for `tinkerbellmachines/finalizers` and `clusters/finalizers`, and `delete` on bmc Jobs, whose
  owner references it changes when a cluster is moved.
- v0.13.0 could not patch bmc Jobs at all, which kept a paused machine that owns one from being moved
  (see [Moving clusters](CLUSTERCTL-MOVE.md)). That is fixed.

### New in the API

| Field | What it is for |
|---|---|
| `spec.interruptible` (machines, machine templates, pools), `TinkerbellMachine` `status.interruptible` | Hardware that can be taken back. See [Interruptible machines](INTERRUPTIBLE.md) |
| `TinkerbellMachineTemplate` `status.capacity`, `status.nodeInfo` | Autoscaling a node group from zero. See [Cluster autoscaler](AUTOSCALING.md) |

`status.failureDomain` of a TinkerbellMachine is unchanged, but Cluster API v1.13 and later copy it to
the Machine's `status.failureDomain`.

### Manager

`--kube-api-qps` and `--kube-api-burst` limit the manager's calls to the management cluster. They
default to 100 and 200, as in Cluster API's own managers; earlier releases ran with
controller-runtime's 20 and 30.

### Templates

`templates/cluster-template*.yaml` create the Cluster API objects as `v1beta2`. Cluster API plans to
stop serving its `v1beta1` API in v1.16; manifests of your own that still use
`cluster.x-k8s.io/v1beta1`, `bootstrap.cluster.x-k8s.io/v1beta1` or
`controlplane.cluster.x-k8s.io/v1beta1` need the same change: references name an `apiGroup` instead of
an `apiVersion`, a KubeadmControlPlane's `infrastructureRef` moves under `machineTemplate.spec`, and
`kubeletExtraArgs` becomes a list of `name` and `value`.

### Dependencies

| Dependency | v0.13.x | v0.14.x |
|---|---|---|
| `sigs.k8s.io/cluster-api` | v1.12.5 | v1.15.0 |
| `sigs.k8s.io/controller-runtime` | v0.23.x | v0.25.3 |
| `k8s.io/api` | v0.35.x | v0.37.x |

## What Changed in v0.7.x (v1beta2 Contract)

### API Type Changes

| Change | Before (v0.6.x) | After (v0.7.x) |
|---|---|---|
| CAPI import path | `sigs.k8s.io/cluster-api/api/v1beta1` | `sigs.k8s.io/cluster-api/api/core/v1beta2` |
| `ControlPlaneEndpoint` | required, value type | optional, pointer (`*clusterv1.APIEndpoint`) |
| `Machine.Spec.Version` | `*string` | `string` |
| `Cluster.Spec.InfrastructureRef` | `*corev1.ObjectReference` | `clusterv1.ContractVersionedObjectReference` |
| `Cluster.Spec.Paused` | `bool` | `*bool` |
| Webhook interfaces | `webhook.CustomValidator` / `webhook.CustomDefaulter` | `admission.Validator[T]` / `admission.Defaulter[T]` |
| Webhook builder | `ctrl.NewWebhookManagedBy(mgr).For(obj)` | `ctrl.NewWebhookManagedBy(mgr, obj)` |

### New Status Fields (Required by v1beta2 Contract)

Both `TinkerbellCluster` and `TinkerbellMachine` now include `Initialization` status:

```go
// TinkerbellClusterStatus
Initialization *TinkerbellClusterInitializationStatus

// TinkerbellClusterInitializationStatus
Provisioned *bool  // Set to true when infrastructure is ready

// TinkerbellMachineStatus
Initialization *TinkerbellMachineInitializationStatus

// TinkerbellMachineInitializationStatus
Provisioned *bool  // Set to true when machine is provisioned
```

The `Initialization.Provisioned` field is part of the CAPI contract and is used to orchestrate cluster/machine provisioning.

### Controller Changes

- `ClusterPausedTransitionsOrInfrastructureReady` predicate renamed to `ClusterPausedTransitionsOrInfrastructureProvisioned`
- Cluster readiness now checks both `Status.Ready` and `Status.Initialization.Provisioned`

### Manifests and Templates

New manifests should use `v1beta2` API versions:

```yaml
apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
kind: TinkerbellCluster
```

Existing `v1beta1` manifests continue to work — the conversion webhook
automatically converts them to `v1beta2` for storage:

```yaml
# Still accepted
apiVersion: infrastructure.cluster.x-k8s.io/v1beta1
kind: TinkerbellCluster
```

CAPI v1.12 uses the CRD labels to determine which API version to use. Users
upgrading from v0.6.x do **not** need to update existing manifests, though
new manifests should prefer `v1beta2`.

### metadata.yaml

The `metadata.yaml` file maps release series to contracts for `clusterctl`:

```yaml
releaseSeries:
  - major: 0
    minor: 7
    contract: v1beta2  # New
  - major: 0
    minor: 6
    contract: v1beta1
```

### Dependencies

| Dependency | v0.6.x | v0.7.x |
|---|---|---|
| `sigs.k8s.io/cluster-api` | v1.10.4 | v1.12.5 |
| `sigs.k8s.io/controller-runtime` | v0.21.0 | v0.23.3 |
| `k8s.io/api` | v0.33.x | v0.35.x |
| `tinkerbell/api` | v0.22.x | v0.23.x |
| Go | 1.24.1 | 1.25.0 |
