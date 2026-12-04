# Deprovisioning: cleaning Hardware on delete

When a machine is deleted, CAPT powers its Hardware off and releases it; the disks keep whatever the
machine wrote, including the cluster's configuration. `spec.deprovision` runs Tasks on the Hardware first,
typically to wipe the disks.

```yaml
apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
kind: TinkerbellMachineTemplate
metadata:
  name: workers
spec:
  template:
    spec:
      tasks: [...]                 # how the machine is provisioned
      deprovision:
        timeoutSeconds: 1800
        tasks:
          - name: wipe
            taskInline:
              actions:
                - name: wipe-disks
                  image: alpine:3.20
                  timeoutSeconds: 600
                  args:
                    - /bin/sh
                    - -c
                    - |
                      apk add --no-cache util-linux
                      for disk in {{ range .hardware.spec.storageDevices }}{{ .name }} {{ end }}; do
                        wipefs --all --force "$disk"
                        blkdiscard --force "$disk" || true
                      done
```

The `wipe` Action does the same without a shell or a package download, and refuses a disk that is mounted,
used as swap, or held by device-mapper, LVM, md or crypt. It needs the disks named explicitly:

```yaml
      deprovision:
        tasks:
          - name: wipe
            taskInline:
              actions:
                - name: wipe-disks
                  image: quay.io/tinkerbell/actions/wipe:latest   # the fork publishes ghcr.io/tinkerbell-community/actions/wipe
                  timeoutSeconds: 300
                  env:
                    DEST_DISKS: /dev/nvme0n1
```

It discards each disk and zeroes the first and last MiB (`ZERO_MIB`) of every partition and of the disk, which
clears partition tables and file system, LVM, md and ZFS signatures. `DEST_DISKS` can be templated from the
Hardware, for example `{{ (index .hardware.spec.storageDevices 0).name }}`; check that the Hardware lists the
disks you mean to erase first.

- The Tasks run as a Workflow named `<machine>-deprovision`, with the same boot options as provisioning
  Tasks, so the machine boots the installer environment again. The Hardware's user data is removed first.
- Deletion waits for the Workflow, for at most `timeoutSeconds` (default 1800) from when CAPT created it,
  measured by CAPT itself: Tinkerbell's own Workflow timeout only starts once an action runs, which never
  happens on a machine that does not boot into the installer.
- If the deprovision fails or times out, deletion goes on anyway, and the Hardware is annotated
  `hardware.tinkerbell.org/capt-deprovision-failed` so that no machine selects it until an operator has
  checked it and removed the annotation (see [machine lifecycle](MACHINE-LIFECYCLE.md)).
- Hardware without a BMC cannot be booted into the installer, and Hardware that was never provisioned has
  nothing to clean; both are released without deprovisioning, with a `DeprovisionSkipped` event.
- `deprovision` is read when the machine is deleted, so changing it never touches a running machine.

## Talos

For Talos machines, the bootstrap provider's `resetOnDelete` resets the node through the Talos API before it
is powered off, which is faster than booting an installer and wiping. Use one or the other.
