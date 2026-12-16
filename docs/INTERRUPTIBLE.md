# Interruptible machines

Some Hardware can be taken back at any time: machines borrowed from another team, a lab that is
re-imaged on a schedule, capacity that is only spare for now. Cluster API calls a Machine on such
infrastructure interruptible, the way a spot instance is on a cloud provider.

Label the Hardware, and ask for it on the machines that may use it:

```yaml
apiVersion: tinkerbell.org/v1alpha2
kind: Hardware
metadata:
  name: lab-7
  labels:
    infrastructure.cluster.x-k8s.io/interruptible: "true"
---
apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
kind: TinkerbellMachineTemplate
metadata:
  name: workers-borrowed
spec:
  template:
    spec:
      interruptible: true
```

`interruptible` is also a field of a TinkerbellMachinePool and of a TinkerbellMachine.

- A machine with `interruptible: true` only selects Hardware that carries the label with the value
  `true`. A machine without it never selects such Hardware. The rule is added to every term of the
  machine's `hardwareAffinity`, so a selector cannot get around it.
- There is no fallback to Hardware of the other kind. With none free, the machine waits with
  `HardwareSelected=False` and reason `NoHardwareAvailable`.
- Every TinkerbellMachine reports in `status.interruptible` whether the Hardware it holds carries the
  label. Cluster API then puts the label `cluster.x-k8s.io/interruptible` on the machine's Node, which
  workloads can select or avoid.
- The status follows the Hardware. Labelling the Hardware of a running machine makes that machine
  interruptible; the machine keeps the Hardware.
- `spec.interruptible` cannot be changed once the machine has Hardware. Changing it in a
  TinkerbellMachineTemplate or TinkerbellMachinePool replaces the machines, as any other change does.

CAPT does not know when Hardware is taken back. Cover interruptible machines with a
MachineHealthCheck, so that a machine whose Node goes away is replaced. Do not use interruptible
Hardware for control plane machines: losing several at once loses etcd quorum.
