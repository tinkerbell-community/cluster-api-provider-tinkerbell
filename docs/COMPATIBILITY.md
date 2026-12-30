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

CAPT v0.15 does not use the Template kind at all: it provisions machines from `v1alpha2` Tasks
only, and neither reads, creates nor deletes a Template. See
[What Changed in v0.15.x](#what-changed-in-v015x-tasks-only).

| CAPT | Tinkerbell (tinkerbell-community) |
| ---- | --------------------------------- |
| v0.15.0 (unreleased) | v0.30.0-alpha.1 or later, and nothing earlier: it serves `v1alpha2` next to `v1alpha1` through conversion webhooks and translates Templates to Tasks. Built against API module v0.30.0-alpha.1. See [What Changed in v0.15.x](#what-changed-in-v015x-tasks-only) |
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
own copies of the `v1alpha2` Task and boot option types `tasks` and `spec.bootOptions` are written
with (see below). Only its `v1beta1` version still embeds Tinkerbell `v1alpha1` types, the
customboot actions of its `spec.bootOptions`, through the same `replace`.
Go's `replace` directives only apply in the module being built, so a Go project that imports
CAPT's API must add it too, at the version CAPT's `go.mod` names (v0.30.0-alpha.1 for CAPT v0.15, v0.29.0 for CAPT v0.12 to v0.14):

```
replace github.com/tinkerbell/tinkerbell/api => github.com/tinkerbell-community/tinkerbell/api v0.30.0-alpha.1
```

| Object | API version | What CAPT does with it |
|---|---|---|
| `Hardware` | `tinkerbell.org/v1alpha2` | Selects and claims it (labels, finalizer), writes `spec.instance.userData`, `spec.agent.id` (see below), the IPAM address, and the provisioned annotation, all as merge patches of those fields only |
| `Workflow` | `tinkerbell.org/v1alpha2` | Creates one per machine, every task targeting the machine's Hardware; follows its `Succeeded` condition (`TimedOut` is a timeout, any other `False` a failure) |
| `Task` | `tinkerbell.org/v1alpha2` | Creates the Tasks of a machine's inline `tasks` entries, `<machine>-<name>`; reads, and never changes, the Tasks `taskRef` entries and the `capt-task-refs` annotation name, and the Tasks Tinkerbell translated a `v1beta1` cluster's `templateOverrideRef` Template to |
| `Job` | `bmc.tinkerbell.org/v1alpha2` | Creates power off (deletion) and power cycle (in-place recovery) Jobs that reference the Hardware |

`TinkerbellMachine` and `TinkerbellCluster` (and their templates) have `tasks`: `v1alpha2` Tasks,
inline or by reference, each with optional `v1alpha2` boot options, which CAPT runs in a
Workflow (see [Customize the provisioning template](QUICK-START.md#customize-the-provisioning-template)).
Their fields are CAPT's own copies of Tinkerbell's: CAPT's CRDs do not change with Tinkerbell's,
and CAPT converts each entry when it creates the Workflow:

- **Inline Tasks:** the template text of an inline Task is Tinkerbell's to render and is passed
  on as written, so it uses Tinkerbell's current `v1alpha2` paths (`.workflow.spec.vars.x`,
  `.hardware.spec.instance.userData`, ...). Up to v0.14, CAPT rewrote paths of the fork's
  earlier `v1alpha2` shape (v0.28, such as `.workflow.spec.globals.templateMap.x`); it no longer
  does, and a Task that still uses them fails to render (`WorkflowNotRendered`). `retries` and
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

### Tinkerbell v1alpha1 Templates: through v1beta1 only

`v1beta2` has no field for a Tinkerbell `v1alpha1` Template, and CAPT's controllers never see
one. CAPT's `v1beta1` API version keeps its `v1alpha1` fields, and its conversion webhook
translates them, the way Tinkerbell converts its own `v1alpha1` kinds:

| `v1beta1` | `v1beta2` |
|---|---|
| `templateOverride` (machine, machine template, cluster) | `tasks`: one inline Task for each of the Template's tasks, converted with Tinkerbell's own Template conversion, which also rewrites `v1alpha1` template data (`{{ index .Hardware.Disks 0 }}`, `{{.device_1}}`) to its `v1alpha2` form |
| `templateOverrideRef` (cluster) | the annotation `infrastructure.cluster.x-k8s.io/v1beta1-template-ref` on the cluster. A conversion reads no other object. Machines without tasks of their own run the Tasks Tinkerbell translated that Template to (`<template>-<task>`), which CAPT finds by their annotations; the Template itself is never read and may be gone |
| `bootOptions` with `v1alpha1` boot modes and `custombootConfig` actions | `bootOptions` with `v1alpha2` boot modes and `customboot` operations: `iso` becomes `isoboot`, each action becomes the operation that does the same, a one-time boot device becomes a boot device operation (one that is not `persistent`), and a `secureBoot` action becomes a `secureBoot` operation (`allowCustomKeys` is its `policy`, `databaseResetKeys` its `resetKeys` with a `database`) |

What `v1beta2` cannot represent is kept in the object's
`conversion.infrastructure.cluster.x-k8s.io/v1beta1` annotation, so an object reads back through
`v1beta1` as it was written for as long as the converted content is not changed through
`v1beta2`. Once the tasks are changed, `v1beta1` no longer shows a `templateOverride`.

A Template that has no `v1alpha2` form is not translated: its structure depends on templating
(`range`, `if` around tasks or actions, `toYaml`, ...), it uses data with no `v1alpha2`
equivalent, it has more than 32 tasks, or one of its tasks runs on another worker than the
machine (`{{.device_1}}`). The conversion does not fail; the object gets no tasks and the reason
in its `infrastructure.cluster.x-k8s.io/v1alpha2-translation` annotation, and the validating
webhook rejects the write with that reason. Objects stored that way before are left writable.
A Template's `global_timeout` has no `v1beta2` field and is not carried over.

Deleting a machine removes its Workflow and the Tasks CAPT created for it.

### Hardware fields CAPT uses

| v1alpha1 | v1alpha2 |
|---|---|
| `spec.disks[].device` | `spec.storageDevices[].name` |
| `spec.userData` | `spec.instance.userData` |
| `spec.metadata.instance.id` (`device_1`, ISO URL, the Agent the Workflow runs on) | `spec.instance.lookupID`, or `spec.agent.id` when it is empty |
| `spec.interfaces[0]` (node address, IPAM interface) | the primary interface: for Hardware created through `v1alpha1` its first interface with a MAC, otherwise the one `spec.agent.id` names, otherwise the lowest MAC |
| `spec.interfaces[].dhcp.ip` `address`, `netmask`, `gateway` | `spec.networkInterfaces[<mac>].ipam.ipv4` (or `ipv6`) `address`, `prefix`, `gateway` |
| `spec.bmcRef` | `spec.bmc` (its `host`). Tinkerbell moves the connection of a `v1alpha1` bmc Machine named by a `bmcRef` into `spec.bmc`; until it has, CAPT sees no BMC |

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
| v0.15.x | v1beta2 | >= v1.12.x, built against v1.15.x | `v1beta2` (storage, Tinkerbell `v1alpha2` terms only) + `v1beta1` (served, deprecated) | v1.35+ | 1.26+ |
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
  and `TinkerbellMachineConfig` live here. All resources are stored as v1beta2 in etcd. It is
  written in Tinkerbell `v1alpha2` terms only.
- **v1beta1** — The spoke (served) version. Existing v1beta1 manifests and
  clients continue to work. Resources are converted on the fly by the webhook. It is the only
  version with Tinkerbell `v1alpha1` content (see
  [Tinkerbell v1alpha1 Templates](#tinkerbell-v1alpha1-templates-through-v1beta1-only)).

### Conversion Details

| v1beta1 Field | v1beta2 Field | Notes |
|---|---|---|
| `templateOverride` | `tasks` | The Template's tasks as inline Tasks; the Template text is kept in a conversion annotation and reads back while the tasks are unchanged. Up to v0.14: `templateInline` |
| `templateOverrideRef` | *(annotation)* | `infrastructure.cluster.x-k8s.io/v1beta1-template-ref`. Up to v0.14: `templateRef` |
| `bootOptions` (`v1alpha1` boot mode, `custombootConfig`) | `bootOptions` (`v1alpha2` boot mode, `customboot`) | Converted; the `v1beta1` form is kept in a conversion annotation when it does not convert back |
| *(none)* | `tasks` | Tasks written through v1beta2 are kept in a conversion annotation, so a v1beta1 round trip preserves them |
| `status.instanceStatus` | `status.state` | Renamed, same underlying type |
| `imageLookup*` fields | *(removed)* | Unused; kept in a conversion annotation and read back through v1beta1 |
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

## What Changed in v0.15.x (Tasks only)

CAPT v0.15 follows Tinkerbell's move to `v1alpha2`: `v1beta2`, the version CAPT stores and its
controllers work with, describes provisioning in Tinkerbell `v1alpha2` terms only. Tinkerbell
`v1alpha1` content is accepted through CAPT's `v1beta1` version alone and converted by its
conversion webhook.

### Removed from v1beta2

| Removed | Use instead |
|---|---|
| `templateInline`, `templateRef` on TinkerbellMachine, TinkerbellMachineTemplate, TinkerbellMachinePool(Template), TinkerbellCluster(Template) | `tasks` |
| `bootOptions.custombootConfig` (`v1alpha1` bmc actions), boot mode `iso` | `bootOptions.customboot` (`preOperations`, `postOperations`), boot mode `isoboot` |
| Hardware annotation `hardware.tinkerbell.org/capt-template-override` | `hardware.tinkerbell.org/capt-task-refs` |
| Workflows in `v1alpha1` compatibility mode, and the Template CAPT created for them | Every Workflow runs Tasks |
| Rewriting of inline Task template paths from the fork's v0.28 `v1alpha2` shape | Write Tinkerbell's current `v1alpha2` paths |

The manager no longer has, or needs, any permission on `templates`.

### Before you upgrade

A CRD field that is removed is dropped from stored objects when they are next read: an object
that still sets `templateInline`, `templateRef` or `bootOptions.custombootConfig` has lost them
after the upgrade, and new machines from an object without a provisioning source fail with
`no tasks found` (the TinkerbellMachine's `Provisioned` condition says so, with reason
`WorkflowNotCreated`). Machines that are already provisioned are not affected.

This includes what was written through `v1beta1`. Since v0.7 CAPT stores every object as
`v1beta2`, and up to v0.14 it stored a `v1beta1` `templateOverride` as `templateInline`, a
`templateOverrideRef` as `templateRef` and `custombootConfig` as it was. Those objects lose the
fields in the same way, and read back without them in `v1beta1` too: the `v1beta1` conversion
described above applies to what is written through `v1beta1` from v0.15 on, not to what v0.14
stored.

With v0.14 (or any release from v0.10 on) still installed:

1. Find what uses the removed fields:

   ```sh
   for kind in tinkerbellclusters tinkerbellmachinetemplates tinkerbellmachinepools tinkerbellmachinepooltemplates tinkerbellclustertemplates; do
     kubectl get "$kind" -A -o json | jq -r '.items[] | (.spec.template.spec // .spec) as $s
       | select($s.templateInline or $s.templateRef or $s.bootOptions.custombootConfig or $s.bootOptions.bootMode == "iso")
       | "\(.kind) \(.metadata.namespace)/\(.metadata.name)"'
   done
   kubectl get hardware -A -o json | jq -r '.items[]
     | select(.metadata.annotations["hardware.tinkerbell.org/capt-template-override"]) | "\(.metadata.namespace)/\(.metadata.name)"'
   ```

2. Replace each with `tasks` (see
   [From a template to tasks](QUICK-START.md#from-a-template-to-tasks)). A TinkerbellCluster and
   a TinkerbellMachinePool can be edited in place. A TinkerbellMachineTemplate is immutable:
   create a new one and point the MachineDeployment, control plane or ClusterClass at it, which
   rolls the machines out unless your bootstrap provider updates them in place.
3. Replace the Hardware annotation with `hardware.tinkerbell.org/capt-task-refs`, naming Tasks.
4. Rewrite `bootOptions.custombootConfig` as `bootOptions.customboot`, and boot mode `iso` as
   `isoboot`. Every action has an operation: `oneTimeBootDeviceAction` is a `bootDevice`
   without `persistent`, and `secureBoot` keeps its name with `enabled`, `policy`, `resetKeys`
   and `certificateImport`.

If you keep `v1beta1` manifests and would rather not rewrite them, applying them again after
the upgrade does the same for what can be edited: the conversion webhook turns a
TinkerbellCluster's `templateOverride` into `tasks`, and remembers a `templateOverrideRef`, as
described above. It does not help a TinkerbellMachineTemplate that was upgraded with the
removed fields: its spec is immutable, so the apply is refused. Apply the manifest under a new
name and point the MachineDeployment, control plane or ClusterClass at that.

Objects still stored as `v1beta1` (created before v0.7 on a cluster that never ran v0.14, whose
migrator rewrote them) need nothing: they are converted when read.

### Tinkerbell

CAPT v0.15 is built against the Tinkerbell API of v0.30.0-alpha.1, and needs that release or
a later one. Tinkerbell there replaces each `v1alpha1` Template by Tasks named `<template>-<task>` and each bmc Machine
by the `spec.bmc` of the Hardware that referenced it, so the objects CAPT reads are `v1alpha2`
whichever version they were written in. Templates an earlier CAPT created for a machine in
another namespace than the machine's had no owner reference; CAPT no longer deletes them.
Tinkerbell replaces them by Tasks, which you can delete by the label
`capt.tinkerbell.org/machine-name`.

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
