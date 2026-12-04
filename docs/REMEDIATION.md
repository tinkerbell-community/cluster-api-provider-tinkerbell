# Remediation: power cycle before replacing

A MachineHealthCheck normally remediates an unhealthy machine by deleting it, which on bare metal means
re-imaging a host that may only have needed a reboot. With a `TinkerbellRemediationTemplate`, CAPT power
cycles the machine through its BMC first and only hands it back for replacement when that does not help.

```yaml
apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
kind: TinkerbellRemediationTemplate
metadata:
  name: power-cycle
spec:
  template:
    spec:
      strategy:
        type: Reboot
        retryLimit: 1        # power cycles before giving up (1-10)
        timeoutSeconds: 600  # wait after each for the machine to be healthy (at least 120)
---
apiVersion: cluster.x-k8s.io/v1beta2
kind: MachineHealthCheck
metadata:
  name: workers
spec:
  clusterName: example
  selector:
    matchLabels:
      cluster.x-k8s.io/deployment-name: example-workers
  checks:
    nodeStartupTimeoutSeconds: 1800
    unhealthyNodeConditions:
      - type: Ready
        status: Unknown
        timeoutSeconds: 300
      - type: Ready
        status: "False"
        timeoutSeconds: 300
  remediation:
    templateRef:
      apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
      kind: TinkerbellRemediationTemplate
      name: power-cycle
```

## What happens

The MachineHealthCheck creates a `TinkerbellRemediation` named after the unhealthy Machine. CAPT then:

1. powers the machine off with a Rufio Job (`<machine>-remediation-<n>`);
2. puts the `node.kubernetes.io/out-of-service:NoExecute` taint on its Node, so Kubernetes deletes its pods
   and detaches their volumes instead of waiting for a kubelet that is gone (skipped when the workload
   cluster cannot be reached);
3. powers the machine on (`<machine>-remediation-<n>-on`), and waits `timeoutSeconds`.

If the machine becomes healthy, the MachineHealthCheck deletes the remediation and CAPT removes the taint.
If not, CAPT power cycles it again, up to `retryLimit` times, and then sets the Machine's `OwnerRemediated`
condition to `False`: its MachineSet or control plane provider then replaces it as it would without a
template. The same happens at once when the Hardware has no BMC or the machine was never provisioned.

`kubectl get tinkerbellremediations` shows the phase (`Running`, `Waiting`, `Escalated`) and the retries.
A remediation keeps a copy of its progress in the `capt.tinkerbell.org/remediation-progress` annotation, so it
carries on after `clusterctl move` (see [moving clusters](CLUSTERCTL-MOVE.md)).

## Control plane machines

A MachineHealthCheck with a remediation template takes remediation away from the control plane provider
until the template gives up. The Talos control plane provider's own remediation checks etcd quorum before
it replaces anything; a power cycle does not. Use the template for workers. For control planes, use it only
if a short power cycle of one control plane machine is acceptable, and keep `retryLimit` at 1 so the
control plane provider takes over quickly.
