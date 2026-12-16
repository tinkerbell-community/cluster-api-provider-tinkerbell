# Failure domains and Node labels

## Failure domains

A failure domain is a group of machines that can fail together: a rack, a power circuit, a switch. Declare
them on the TinkerbellCluster and label each Hardware with the domain it is in:

```yaml
apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
kind: TinkerbellCluster
metadata:
  name: example
spec:
  failureDomains:
    - name: rack-a
      controlPlane: true
    - name: rack-b
      controlPlane: true
    - name: rack-c
      controlPlane: false
---
apiVersion: tinkerbell.org/v1alpha2
kind: Hardware
metadata:
  name: node-1
  labels:
    infrastructure.cluster.x-k8s.io/failure-domain: rack-a
```

- The domains are reported in the TinkerbellCluster's `status.failureDomains`, from where Cluster API
  offers them to control plane providers, which spread control plane machines across the domains marked
  `controlPlane: true`. The Talos control plane provider does this the way the kubeadm one does.
- A machine placed in a domain only selects Hardware labelled with that domain. There is no fallback to
  another domain: with no free Hardware in it, the machine waits with `HardwareSelected=False` and reason
  `NoHardwareAvailable`.
- MachineDeployments are not spread automatically. Set `spec.template.spec.failureDomain`, typically one
  MachineDeployment per domain.
- Every TinkerbellMachine reports the domain of its Hardware in `status.failureDomain`, whether or not it
  asked for one. Cluster API v1.13 and later copy that to the Machine's `status.failureDomain`; v1.12
  does not. A Machine's `spec.failureDomain` is the domain it was placed in, and is empty for one that
  was placed in none.

## Copying Hardware labels to Nodes

`nodeLabelSync` copies Hardware labels to each machine's Node, so that workloads can be scheduled by
hardware properties or location:

```yaml
spec:
  nodeLabelSync:
    prefixes:
      - topology.kubernetes.io/
      - example.com/
```

- Every label of the Hardware whose key starts with one of the prefixes is set on the Node once the
  machine is provisioned and has a Node, and kept in sync on every resync.
- CAPT records the keys it set in the Node annotation `capt.tinkerbell.org/synced-labels` and only removes
  those, so labels set on the Node by anyone else are left alone.
- Labels in the `kubernetes.io` and `k8s.io` domains (other than `topology.kubernetes.io`) and CAPT's own
  labels are never copied, and such prefixes are refused.
- CAPT reaches the workload cluster through its `<cluster>-kubeconfig` Secret, as Cluster API does.
