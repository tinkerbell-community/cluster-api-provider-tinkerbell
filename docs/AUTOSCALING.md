# Cluster autoscaler

The [cluster autoscaler](https://github.com/kubernetes/autoscaler/tree/master/cluster-autoscaler/cloudprovider/clusterapi)
scales the MachineDeployments that carry its size annotations:

```yaml
apiVersion: cluster.x-k8s.io/v1beta2
kind: MachineDeployment
metadata:
  name: workers
  annotations:
    cluster.x-k8s.io/cluster-api-autoscaler-node-group-min-size: "0"
    cluster.x-k8s.io/cluster-api-autoscaler-node-group-max-size: "5"
```

The autoscaler does not know how much Hardware there is. Set the maximum size to no more than the
number of Hardware the machine template can select. A machine created beyond that waits with
`HardwareSelected=False` and reason `NoHardwareAvailable`.

## Scaling up from zero

A node group with no Nodes has nothing the autoscaler could learn the size of a new Node from. CAPT
reports it in the status of the TinkerbellMachineTemplate:

```yaml
apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
kind: TinkerbellMachineTemplate
metadata:
  name: workers
spec:
  template:
    spec:
      hardwareAffinity:
        required:
          - labelSelector:
              matchLabels:
                role: worker
status:
  capacity:
    cpu: "16"
    memory: "67108864Ki"
  nodeInfo:
    architecture: amd64
    operatingSystem: linux
```

- `capacity` is taken from the inventory Tinkerbell keeps in each Hardware's `status.attributes`. CAPT
  looks at every Hardware the template can select: the Hardware matching any term of its
  `hardwareAffinity`, or all Hardware without one, and only [interruptible](INTERRUPTIBLE.md) Hardware
  for an interruptible template. Hardware a machine holds counts too.
- `cpu` is the smallest number of logical CPUs among that Hardware and `memory` the smallest amount of
  usable memory, so the autoscaler is never promised more than the machine it gets may have. Give a
  node group Hardware of one size if that is too pessimistic.
- The inventory taken from within the running machine is preferred over the one read from the BMC.
  Hardware without an inventory is left out of `capacity`; with no inventory at all there is no
  `capacity`.
- `nodeInfo.architecture` comes from the Hardware's `spec.platform.arch`. It is left out when the
  Hardware is not all of one architecture.
- GPUs and other extended resources are not reported: their resource names depend on the device plugin.
- The status is refreshed when the template changes and on every resync of the manager
  (`--sync-period`, 10 minutes by default), not when Hardware changes.

The autoscaler needs permission to get, list and watch `tinkerbellmachinetemplates` in the management
cluster.

Annotations on the MachineDeployment take precedence over what the template reports. Use them for what
CAPT does not report, or to override it:

```yaml
metadata:
  annotations:
    capacity.cluster-autoscaler.kubernetes.io/cpu: "16"
    capacity.cluster-autoscaler.kubernetes.io/memory: "64G"
    capacity.cluster-autoscaler.kubernetes.io/gpu-type: nvidia.com/gpu
    capacity.cluster-autoscaler.kubernetes.io/gpu-count: "2"
```

MachinePools have no such report: Cluster API defines it for machine templates only.
