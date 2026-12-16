# Machine pools

A Cluster API `MachinePool` can use a `TinkerbellMachinePool` as its infrastructure. The pool
provisions one `TinkerbellMachine` per replica, each on its own Hardware, exactly as a
`MachineDeployment` would. Cluster API then creates a `Machine` for each of them (MachinePool
Machines), so every replica can be drained, deleted and health-checked like any other Machine.

The `MachinePool` feature gate of Cluster API must be on. It is on by default. CAPT starts the
pool controller only when the `MachinePool` CRD is installed. Machine pools need CAPT v0.13.0 or
later and, for Talos, CABPT v0.12.0 or later.

```yaml
apiVersion: cluster.x-k8s.io/v1beta1
kind: MachinePool
metadata:
  name: pool-a
spec:
  clusterName: my-cluster
  replicas: 3
  template:
    spec:
      clusterName: my-cluster
      version: v1.37.0
      bootstrap:
        configRef:
          apiVersion: bootstrap.cluster.x-k8s.io/v1beta1
          kind: TalosConfig
          name: pool-a
      infrastructureRef:
        apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
        kind: TinkerbellMachinePool
        name: pool-a
---
apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
kind: TinkerbellMachinePool
metadata:
  name: pool-a
spec:
  # The same fields as a TinkerbellMachine: hardwareAffinity, tasks, addressFromPool, ...
  hardwareAffinity:
    required:
      - labelSelector:
          matchLabels:
            pool: a
```

`templates/cluster-template-machinepool.yaml` is a complete cluster with a pool of workers
(`clusterctl generate cluster --flavor machinepool`). For a ClusterClass, reference a
`TinkerbellMachinePoolTemplate` from the class's `machinePools` section.

## Bootstrap data

All the replicas of a pool share one bootstrap data Secret. Put the `PROVIDER_ID` placeholder in
it wherever the node's provider ID belongs (for example the kubelet's `provider-id` argument).
CAPT replaces it with each replica's own provider ID when it writes the Hardware's user data.

The pool waits until the `MachinePool` has bootstrap data before it creates any replica. Its
`ReplicasReady` condition says `WaitingForBootstrapData` until then.

## Scaling

- **Up:** the pool creates the missing `TinkerbellMachine`s at once. Each picks free Hardware
  that matches its affinity. A replica stays unprovisioned while no Hardware is free.
- **Down:** the pool deletes the `Machine` of each excess replica. Cluster API drains the node
  and deletes the `TinkerbellMachine`, which deprovisions its Hardware as usual. The pool removes
  first the Machines marked with `cluster.x-k8s.io/delete-machine`, then unhealthy ones, then
  replicas that never provisioned, then outdated ones, then the newest.

## Health checks

A `MachineHealthCheck` can watch the replicas: Cluster API copies the MachinePool template's
labels to each replica's Machine, so select on those. When the health check asks for a replica to
be remediated, the pool deletes its Machine and creates a replacement, as a MachineSet does for a
MachineDeployment. Cluster API leaves this to the pool; it does not remediate MachinePool Machines
itself.

With a `TinkerbellRemediationTemplate` on the health check, a replica is power cycled first and
only replaced when that does not bring its node back. See [REMEDIATION.md](REMEDIATION.md).

## Failure domains

Replicas are not spread across failure domains. Cluster API places no MachinePool Machine in a
domain, so a replica takes any free Hardware that matches the pool's affinity. To keep a pool in
one domain, select on the Hardware's `infrastructure.cluster.x-k8s.io/failure-domain` label in
`hardwareAffinity`, and use one pool per domain to spread. See
[FAILURE-DOMAINS.md](FAILURE-DOMAINS.md).

## Rollouts

A replica is replaced when either of these no longer matches the pool:

- its configuration: every `TinkerbellMachine` field the pool sets, except `deprovision` and
  `reuseInstalledImage`;
- its installer image, when the bootstrap provider records one. The Talos bootstrap provider
  (CABPT) records the image it pins on the bootstrap data Secret as the
  `bootstrap.cluster.x-k8s.io/installer-image` annotation. A new Talos version, or a new
  Image Factory schematic, therefore re-images the replicas.

The pool replaces one replica at a time and never runs more replicas than requested: it deletes
one outdated replica, creates its replacement straight away, and waits until the replacement is
provisioned and nothing else is deleting before it moves on. The replacement takes any free
Hardware that matches, as a new Machine does. The Hardware of the replica it replaces is free
again once that replica is gone, so a rollout needs no spare Hardware; without one, the
replacement waits for the deletion and is installed on the same machine.

`deprovision` and `reuseInstalledImage` are the exceptions: a provisioned machine reads the
first only when it is deleted and the second not at all. The pool copies a change to its replicas
in place, so the next deletion of each runs the new Tasks. See
[DEPROVISIONING.md](DEPROVISIONING.md).

`reuseInstalledImage` has no effect on a pool's replicas today: it relies on annotations the
bootstrap provider sets on each Machine, and CABPT's `resetOnDelete` leaves MachinePools alone.
Every replica is installed in full.

Nothing else rolls the replicas. In particular CAPT does not re-image a replica for a new
Kubernetes version; a bootstrap provider that updates nodes in place (CABPT does) applies that.
Other bootstrap providers, and CABPT without an Image Factory, leave no installer image to
compare, so only configuration changes roll the replicas.

## Deletion

Deleting the `TinkerbellMachinePool` (or its `MachinePool`) deletes the Machine of every
replica, and directly any replica that has no Machine yet. The pool's finalizer is removed once
no replica remains.

## Status

| Field                            | Meaning                                                        |
|----------------------------------|----------------------------------------------------------------|
| `spec.providerIDList`            | The provider IDs of the replicas that have one, sorted.        |
| `status.replicas`                | Every replica the pool owns, including those being deleted.   |
| `status.readyReplicas`           | Replicas not being deleted whose Hardware is provisioned.      |
| `status.upToDateReplicas`        | Replicas not being deleted that match the pool.                |
| `status.initialization.provisioned` | True once the pool has bootstrap data to provision with.    |
| `status.ready`                   | The same, for Cluster API before v1.15, which reads only this. |
| `status.infrastructureMachineKind` | `TinkerbellMachine`: tells Cluster API to create Machines.   |

The `MachinePool`'s own ready and available counts come from Cluster API, which counts the Nodes
of the replicas. Cluster API v1.14 starts watching Nodes for a pool only once the control plane
is initialized, so a pool whose replicas were installed before that can show no ready replica
until its next periodic reconcile (ten minutes by default). The replicas' Machines are not
affected.
