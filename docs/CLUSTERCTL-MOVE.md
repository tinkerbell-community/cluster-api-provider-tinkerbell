# Moving clusters with `clusterctl move`

`clusterctl move` copies a workload cluster's Cluster API objects to another management cluster, for
example from a temporary bootstrap cluster to the cluster it created. This page says what moves, what stays,
and what CAPT does so that a move does not disturb machines.

## What moves and what stays

- **Moves:** the `TinkerbellCluster`, the `TinkerbellMachine`s and their templates, the `IPAddressClaim`s the
  machines own, and the `TinkerbellRemediation`s of their Machines. They follow their owner references to the
  `Cluster`. `TinkerbellRemediationTemplate`s have no owner, since a MachineHealthCheck only names its
  template, so their CRD carries the label `clusterctl.cluster.x-k8s.io/move` and clusterctl moves every one
  in the namespace.
- **Check your IPAM pools.** An IP pool that no `Cluster` owns moves only if its CRD or the pool itself carries
  the `clusterctl.cluster.x-k8s.io/move` label. Without it the claims move and the pool stays behind.
- **Stays:** Hardware, Workflows, Tasks, Templates and bmc Jobs. They belong to Tinkerbell, wherever it runs.
  CAPT finds a machine's Workflows, Tasks and Jobs by name and by the labels
  `capt.tinkerbell.org/machine-name` and `capt.tinkerbell.org/machine-namespace`, so the moved machine finds
  them again, as long as the new management cluster reaches the same Tinkerbell (see
  [remote Tinkerbell](REMOTE-TINKERBELL.md)).
- **Status does not move.** Cluster API never restores `status` in a move. CAPT rebuilds what it needs:
  readiness comes back from the Hardware's `v1alpha1.tinkerbell.org/provisioned` annotation, and
  `status.provisioningAttempts` starts again from zero, so a machine that was failing gets the full
  `--max-provisioning-attempts` again.

## Owner references and `block-move`

When Tinkerbell runs in the management cluster and in the machine's own namespace, CAPT makes the
`TinkerbellMachine` the controller owner of the Workflows, Tasks, Template and bmc Jobs it creates, so that the
garbage collector removes them if the machine is force-removed. `clusterctl move` deletes the source
`TinkerbellMachine` after stripping its finalizers; without more care the garbage collector would then delete
all of those objects too, a Workflow that is still writing a disk included.

CAPT follows the clusterctl provider contract to prevent that:

1. While it reconciles a machine in this mode, CAPT keeps the annotation
   `clusterctl.cluster.x-k8s.io/block-move` on the `TinkerbellMachine`.
2. `clusterctl move` pauses the `Cluster` and waits for every `block-move` annotation to go.
3. When the `Cluster` (or the machine) is paused, CAPT marks the machine with
   `capt.tinkerbell.org/ownership-released`, removes its owner references from the machine's Workflows,
   Tasks, Template and bmc Jobs, and only then removes `block-move`. It lists those objects straight from the
   API server, not from its cache, so one created just before the pause is not missed. The labels stay, so
   nothing loses track of the objects.
4. If the `Cluster` is unpaused without a move, CAPT owns the objects again and sets `block-move` again.

`clusterctl move` waits about two minutes for the annotations to go. If it gives up, check that the CAPT
controller is running and look for errors in its log; the move can be retried. Removing `block-move` by hand
skips step 3, so the garbage collector deletes the objects after the move.

With a [remote Tinkerbell](REMOTE-TINKERBELL.md), or Tinkerbell objects in another namespace, owner references
cannot link them to the machine, nothing needs protecting, and CAPT sets no `block-move`.

A move never waits for a Workflow to finish: Tinkerbell keeps running it, and the moved machine follows it
by name. The source cluster's CAPT does nothing more once the `Cluster` is paused.

## Remediations in progress

A `TinkerbellRemediation` loses its status in a move and gets a new UID, which its Jobs were named after.
CAPT keeps a copy of its progress in the annotation `capt.tinkerbell.org/remediation-progress` (phase, retry
count, when the machine was last powered on, whether it tainted the Node, and the key its Jobs are named
with). The moved remediation restores its status from it and carries on: it follows the same Jobs, removes the
taint it added, and does not power cycle a machine it is already waiting on. A new remediation that the
MachineHealthCheck creates for a later failure has no such annotation and starts afresh.

A remediation that had already given up on power cycling and asked the MachineSet to replace the Machine asks
again after the move, because the Machine's `OwnerRemediated` condition is status and does not move.

clusterctl deletes the source remediation before it removes the remediation's finalizer, so the source CAPT
sees the deletion. Because the object carries `clusterctl.cluster.x-k8s.io/delete-for-move`, CAPT only
removes its finalizer and leaves the Node's `out-of-service` taint to the moved remediation.

## After the move

- The moved `TinkerbellMachine` has a new UID. If the new management cluster also runs Tinkerbell for these
  machines, CAPT takes ownership of the objects again with the new UID.
- Objects left in the source cluster without an owner are no longer cleaned up by the garbage collector. If
  the source cluster is kept, delete them by label:

  ```sh
  kubectl delete workflows,tasks,jobs.bmc.tinkerbell.org -n <namespace> \
    -l capt.tinkerbell.org/machine-namespace=<namespace>
  ```

## Checking a move first

`clusterctl move --dry-run` lists the objects it would move without changing anything, which shows whether the
templates and IPAM pools your clusters use are in the move graph.
