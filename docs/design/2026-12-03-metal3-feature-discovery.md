# Metal3 feature discovery for the Tinkerbell stack

| Field | Value |
| --- | --- |
| Status | Discovery, revision 4. What was built is released (section 11); none of it has run on hardware, which is what is left. |
| Revisions | 1: 2026-12-03, the inventory and ranking (sections 1–8). 2: 2026-12-03, progress, verified claims and a new ranking (section 9). 3: 2026-12-03, what was built after revision 2 (section 10). 4: 2026-12-16, the releases, machine pools and what is left (section 11). |
| Date | 2026-12-03 |
| Covers | Metal3: Cluster API Provider Metal3 (CAPM3), IP Address Manager (IPAM), Bare Metal Operator (BMO), Ironic Standalone Operator (IrSO), metal3-docs proposals. Ours: CAPT, the Tinkerbell fork (incl. Rufio, Smee, Tootles), CABPT, CACPPT, the runtime-extensions repo, the UniFi IPAM provider. |
| Window | 2025-12-03 to 2026-12-03 ("the past year") |

## Summary

**Revision 4 in brief.** Everything revisions 2 and 3 built is released: Tinkerbell v0.29.0, CAPT v0.13.0, CABPT
v0.12.0, CACPPT v0.12.0, the UniFi IPAM provider v0.6.0 and the `wipe` Action image. CAPT v0.13.0 also carries
`reuseInstalledImage` and machine pools, which no Metal3 provider has. The Workflow gate was not ported: nothing
reads what it guarded any more. None of this has run on hardware; the cluster still runs CAPT v0.12.0. Section 11
has the detail.

**Revision 3 in brief.** Every item of revision 2's ranking that needs no hardware, release or owner decision
is now built on unreleased branches: a `wipe` Action, safe `clusterctl move` for CAPT, the Workflow gate on
`v1alpha2`, one Workflow at a time per Hardware, and a watch on BMC credentials, plus fixes for the known limits
section 9.2 listed. A BMC reset operation was built and then dropped, because upstream's `v1alpha2` has none and the
fork keeps to upstream's operations. What is left is the hardware test and the releases, for which there is a runbook,
and several addresses per machine if the second network goes ahead. Section 10 has the detail and two new questions.

**Revision 2 in brief.** Seven of the eight Cluster API gaps below, plus defects 1–6, are now built on unreleased
branches; none has run on hardware, and the cluster still runs the versions from before. Checking what revision 1 left
unverified changed the ranking: BIOS and firmware management drops out, because bmclib cannot do it on our BMCs (Intel
AMT, IP-KVMs speaking Redfish, OpenBMC), and RAID and Redfish event subscriptions have no bmclib support at all. What
comes next is a hardware test and release of what was built, a `wipe` Action, a BMC reset operation in Rufio, and making
`clusterctl move` safe, since the bootstrap-from-scratch path uses it. Section 9 has the detail.

**What Metal3 shipped in the past year.** CAPM3 v1.12–v1.14 and BMO v0.12–v0.14 are released; CAPM3 v1.15 and BMO v0.15
are in beta. The big themes:

- CAPM3 moved to the Cluster API v1beta2 contract (v1.13, breaking) and built out failure domains: hosts mapped by label,
  a Metal3DataTemplate per failure domain and `status.failureDomain` (v1.15 beta). It also gained custom metrics (v1.15
  beta) and DNS servers from IPAM pools (v1.14). It still has **no in-place updates and no MachinePool support**.
- BMO removed ironic-inspector and added three inspection modes, including **fast out-of-band Redfish inspection**
  (v0.14). It also added host conditions, including a `Healthy` condition from BMC health, and a provisioning retry
  limit, plus provisioner plugins and per-host OCI pull secrets. In beta: HostClaim multi-tenancy (alpha gate), **top-of-rack
  switch configuration** (beta gate, off by default), servicing without a reboot, and a v1beta1 BareMetalHost API.
- IPAM added a random allocation strategy and pool capacity status, and fixed several double-allocation bugs.
- IrSO (six minors) added a Prometheus exporter, the Ironic networking service, multi-subnet DHCP, ingress and
  Keepalived options. Ironic HA is still experimental.
- Direction: multi-tenancy (HostClaim, per-tenant switch ports) and day-2 host operations (open proposals for
  `HostOperation`, `HostBMCSettings`, `HostSerialConsole`, `FirmwareInventory`).

**Cluster API features Metal3 has that our provider lacks:**

1. Failure domains. CAPT reports none, so CACPPT, which already spreads control plane machines across failure domains,
   has nothing to spread across.
2. Infrastructure remediation: `Metal3Remediation` power-cycles a host before giving up and letting the owner replace
   the Machine.
3. Deprovision cleaning that can be set per template (`automatedCleaningMode`), plus node reuse. Ours exist only on
   unreleased branches.
4. Templated metadata and network data across several NICs and IP pools (`Metal3DataTemplate`). CAPT claims one address
   for one NIC.
5. Label sync from host to Node.
6. Rich conditions and custom metrics. CAPT has two conditions and no custom metrics.
7. Bounded automatic retry of a failed provisioning. CAPT stops with an error.

**Where our stack is ahead:**

- In-place updates. CABPT implements the CAPI in-place hooks and CAPT power-cycles a stalled update; CAPM3 re-images.
- A remote Tinkerbell cluster.
- Weighted hardware affinity.
- User-defined provisioning Tasks.
- More BMC types: Intel AMT, OpenBMC, ASRock Rack, Supermicro, Home Assistant and RPC.
- Continuous out-of-band inventory.
- A shipped serial console (SecondStar).
- Per-host kernel arguments for the installer environment. Metal3's proposal for these is marked implemented, but the
  code PR is still open.

**Host-management features BMO/Ironic have that Tinkerbell lacks:**

- A host lifecycle state machine with exclusive claiming.
- Disk cleaning, RAID, BIOS settings and firmware updates, including on provisioned hosts ("servicing").
- Desired power state and reboot requests on the host object.
- BMC health as a condition, and BMC event subscriptions.
- Secure boot, and switch-port configuration.
- Provisioning concurrency and retry limits.
- Detached and externally-provisioned hosts.

**Recommended investigations, in order:**

1. Failure domains in CAPT. *(Built, revision 2.)*
2. Reboot-first remediation for MachineHealthChecks. *(Built.)*
3. Deprovision cleaning and node reuse: finish the two unreleased branches and add a generic wipe Task. *(Deprovision
   Tasks built; no wipe Action yet.)*
4. Bounded re-provisioning after a failed Workflow, together with fixing Action retries. *(Built.)*
5. CAPT conditions and metrics. *(Built.)*

Section 6 has the full ranking and the features judged not worth pursuing.

**Defects found while taking the inventory.** These are independent of Metal3 and worth fixing first:

- Rufio never verifies BMC TLS certificates.
- Workflow Action `retries` are dropped by the agent protocol.
- The `tinkerbell.org/disabled` annotation is not enforced.
- The UniFi IPAM provider never releases addresses.

See section 7.

## 1. Scope, sources and method

| Repository | Commit read | Latest release | Commits in window |
| --- | --- | --- | --- |
| metal3-io/cluster-api-provider-metal3 | `68e705c8` (= v1.15.0-beta.1) | v1.14.3 | ~510 |
| metal3-io/baremetal-operator | `124b89e8` | v0.14.3 (v0.15.0-beta.1) | ~640 |
| metal3-io/ip-address-manager | `29564a6` | v1.14.3 | ~290 |
| metal3-io/ironic-standalone-operator | `7953485` | v0.12.0 | ~310 |
| metal3-io/metal3-docs | `c593819` | — | — |
| tinkerbell-community/cluster-api-provider-tinkerbell (CAPT) | `37e1da8` | v0.11.0 | — |
| tinkerbell-community/tinkerbell (fork) | `9fb07f46` | v0.28.8 | — |
| sidero-community CABPT / CACPPT | `51d803e` / `ce86c62` | v0.11.0 / v0.11.1 | — |
| tinkerbell-community/cluster-api-runtime-extensions-tinkerbell | `d22ba95` (branch `bmc-manager`) | v0.1.10 | — |
| ubiquiti-community/cluster-api-ipam-provider-unifi | `1eda978` | v0.5.2 | — |

Method: the source at those commits was read, together with release notes and pull requests (PR numbers below are in
the respective Metal3 repository). Claims that rest on code were checked against it. Nothing was run. The ones that
carry recommendations were re-checked by hand: CAPM3 has no product in-place path, and its remediation sequence; Rufio's
TLS handling, the agent's retry handling and the unenforced annotation; and CAPT's handling of a failed Workflow.

Limits: Metal3's roadmap board and community meeting notes could not be read, so "direction" comes from code, release
notes and proposals only. v1.15 and v0.15 are betas and may change before release. Several of our own documents are
stale (section 7), so our side was taken from code, not docs.

## 2. How the two stacks line up

| Layer | Metal3 | Ours |
| --- | --- | --- |
| CAPI infrastructure provider | CAPM3 (`Metal3Cluster`, `Metal3Machine`, `Metal3DataTemplate`, `Metal3Remediation`, …) | CAPT (`TinkerbellCluster`, `TinkerbellMachine` and templates) |
| Bootstrap and control plane | CABPK + KCP (kubeadm) | CABPT + CACPPT (Talos) |
| Host object | `BareMetalHost` + `HardwareData` (BMO) | `Hardware` v1alpha2 (inventory in `status.attributes`) |
| Provisioning engine | Ironic, driving the ironic-python-agent (IPA) ramdisk | tink controller and server, `tink-agent` in HookOS/CaptainOS, Action images |
| BMC control | Ironic drivers: Redfish family, iDRAC, iLO 5, IPMI | Rufio + bmclib: Redfish (gofish), IPMI, Intel AMT, Dell, Supermicro, ASRock Rack, OpenBMC, Lenovo, RPC, Home Assistant |
| Boot services | Ironic httpd + dnsmasq, deployed by IrSO | Smee: DHCPv4/v6, TFTP, iPXE, UEFI HTTP boot, ISO patching, Raspberry Pi |
| Instance data | Config drive written by Ironic | Tootles: EC2-style and NoCloud metadata |
| Deployment | IrSO (`Ironic` CR) | One `tinkerbell` binary + Helm chart |
| IPAM | Metal3 IPAM (own API and the CAPI IPAM contract) | CAPI IPAM contract; UniFi provider in practice |
| Glue | none | runtime-extensions repo: ClusterClass variables and patches, teardown, janitor, BMC discovery, AMT |

The main difference is the model. A `BareMetalHost` is declarative and driven through a state machine:

> registering → inspecting → preparing → available → provisioning → provisioned → deprovisioning

Its image, RAID, firmware and cleaning settings are fields that Ironic applies.

A Tinkerbell `Hardware` has no lifecycle state. Everything that happens to a machine is a Workflow of container
Actions, created by CAPT, by auto-enrollment or by hand. So Metal3 features of the form "a field that triggers an
Ironic step" usually translate for us into "a Task, or a Rufio Job operation, that CAPT or Rufio runs at the right
moment". Importing the state machine itself is not the goal.

## 3. Metal3 in the past year

### 3.1 CAPM3

- **v1.12.0 (2025-12-19).** Most of this was merged before the window:
  - failure domain support (#2764);
  - pool chosen by annotation, `fromPoolAnnotation` (#2902);
  - v1beta2 conditions (#2713, #2742);
  - gateway from CAPI IPAM claims (#2755);
  - CRD storage migration (#2909).
- **v1.13.0 (2026-05-11), breaking:**
  - v1beta2 API (#3110) and the CAPI v1beta2 contract (#3177);
  - maps turned into lists in `Metal3DataTemplate` (#3209);
  - `timeout` renamed to `timeoutSeconds` in remediation (#3206);
  - the unhealthy annotation renamed to `capm3.metal3.io/unhealthy` (#3269);
  - node reuse made deterministic (#3168);
  - `fromBootMAC` (#3124);
  - namespace isolation of secrets, data claims and host lookups (#3327, #3322, #3288).
- **v1.14.0 (2026-09-09):**
  - DNS servers from IP pools (#3534);
  - block-move annotations for `clusterctl move` (#3459);
  - legacy providerID removed (#3373);
  - `Metal3DataTemplate.spec.clusterName` deprecated (#3520);
  - MariaDB support dropped (#3591).
- **v1.15.0 betas (2026-11-26, 2026-12-02):**
  - custom Prometheus metrics (#3108);
  - `Metal3DataTemplate` per failure domain (#3589);
  - `status.failureDomain` (#3922);
  - `--enable-failure-domain-fallback`, which defaults to true and is documented to flip to false next release;
  - Machine address overrides from metadata (#3324).
- **Still absent:** CAPI in-place updates. The only `CanUpdateMachine` handler is an SSH-based test extension
  for e2e, and the product refuses to change the image of a provisioned host. Also absent are MachinePool and HostClaim
  integration. An open bug lets CAPM3 take a host another consumer holds (#3189, #3516; fix #3432 open).

### 3.2 BMO

- **v0.12.0 (2025-12-17):**
  - ironic-inspector removed (#2755);
  - `spec.inspectionMode` (#2670);
  - LLDP in `HardwareData` (#2752);
  - namespace-scoped mode (#2529);
  - non-Redfish iLO drivers removed (#2750).
- **v0.13.0 (2026-05-08):**
  - host conditions (#2945), including `Healthy` from BMC health (#3013);
  - forced detach (#2955);
  - per-host OCI pull secrets (#2745);
  - multi-arch ramdisk selection (#2966);
  - HostClaim CRD (#2856);
  - iRMC removed and `spec.firmware` deprecated (#3034).
- **v0.14.0 (2026-09-08):**
  - **fast Redfish inspection** without booting a ramdisk (#3482);
  - **provisioning retry limit**, default 5 (#3468);
  - provisioner plugin system (#3166);
  - `BareMetalSwitch` and `HostNetworkAttachment` CRDs (#3046, #3338);
  - HostClaim controller (#3406).
- **v0.15.0 betas:**
  - `BareMetalHost`/`HardwareData` v1beta1 API with conversion (#3673, #3805), with many renames such as `online` →
    `poweredOn`;
  - top-of-rack switch configuration behind the `IronicNetworking` gate (beta, off by default; #3469, #3470, #3687);
  - servicing without a reboot via the `service.metal3.io` annotation (#3799);
  - accelerator inventory (#3601).
- **Current CRD set:** `BareMetalHost`, `HardwareData`, `HostFirmwareSettings`, `FirmwareSchema`,
  `HostFirmwareComponents`, `HostUpdatePolicy`, `BMCEventSubscription`, `PreprovisioningImage`, `DataImage`, `HostClaim`,
  `HostDeployPolicy`, `HostNetworkAttachment`, `BareMetalSwitch`.
- **Limits worth knowing:**
  - Servicing (day-2 changes on a provisioned host) covers firmware settings and updates only. Changing a provisioned
    host's image deprovisions and reprovisions it.
  - Cleaning is `metadata` (partition tables) or `disabled`; there is no full or secure erase.
  - Per-host ramdisk kernel arguments are still an open PR (#2576, since 2025-07).

### 3.3 IPAM

- **v1.13 (2026-05):** moved to the CAPI v1beta2 contract.
- **v1.14 (2026-09):** random allocation strategy (#1359); validation of preallocations and requested IPs.
- **v1.15 beta:** pool capacity in status (#1540).
- **Patch releases:** several double-allocation fixes. The notes state that using both claim types on one pool is "not
  production ready".
- **API:** IPAM serves its own `IPPool`/`IPClaim`/`IPAddress` API and the CAPI `IPAddressClaim` contract from one
  controller, so CAPT could use it unchanged.

### 3.4 IrSO

| Release | Additions |
| --- | --- |
| v0.7.0 (2025-12) | Prometheus exporter, custom CAs, container overrides |
| v0.9.0 (2026-04) | BMC and trusted CA from a Secret or ConfigMap |
| v0.10.0 (2026-06) | Ironic networking service (#566), ingress, Keepalived VIPs, reconcile events |
| v0.11.0 (2026-08) | Multi-subnet DHCP (#673), external callback and image-server URLs |
| v0.12.0 (2026-10) | Tolerations, trusted CA in the ramdisk downloader |

- Each minor adds one Ironic release line and drops the oldest.
- Upgrades with an external database run schema and data migration Jobs.
- HA (a DaemonSet on control plane nodes with external MariaDB) is still experimental.
- Nothing here maps to a gap for us. Our single binary and Helm chart do not need an operator.

### 3.5 Proposals and direction

| Proposal | Status at 2026-12-03 |
| --- | --- |
| Ironic standalone networking (switch ports, #586) | IrSO v0.10; BMO v0.15 beta behind a beta gate |
| Out-of-band (fast) inspection (#687) | Released, BMO v0.14.0 |
| `Metal3DataTemplate` per failure domain | CAPM3 v1.15.0-beta.1 |
| IPPool random allocation (#679) | Released, IPAM v1.14.0 |
| IrSO reconcile events (#672) | Released, IrSO v0.10.0 |
| Node-specific ramdisk kernel args (#552) | Marked implemented, but the code PR (BMO #2576) is still open |
| Open: `HostOperation` (#709), `HostBMCSettings` (#747), `HostSerialConsole` (#751), network multi-tenancy (#745), `FirmwareInventory` (#692), consumer-bound settings (#691), pre-boot file injection (#734), IPA from OCI (#712), control plane endpoint from an IPPool (#723) | Under review |

Metal3 reached CNCF Incubation in August 2025, and graduation self-reviews exist from 2026. The open proposals point the
same way as the releases:

- multi-tenancy: claims, per-tenant networks, consumer-scoped settings;
- imperative day-2 operations on hosts: reboot, rebuild, service, BMC settings, serial console.

## 4. Cluster API layer: CAPM3 compared with ours

"Ours" means CAPT plus whatever CABPT, CACPPT or the IPAM provider contribute.

| Capability | CAPM3 | Ours | Gap |
| --- | --- | --- | --- |
| v1beta2 contract, conversion | Yes (v1.13+) | Yes (CAPT 0.7+) | — |
| ClusterClass | Templates and an example ClusterClass | Templates; runtime-extensions repo adds variables and patches (unreleased) | — |
| MachinePool | No | No infrastructure pool; CABPT updates MachinePool configs in place | — |
| In-place updates | No (test extension only; image changes reprovision) | CABPT hooks: config apply, Talos upgrade, API server wait, MachinePool path; CAPT power-cycles a stalled update | **Ours ahead** |
| Failure domains | Host label `infrastructure.cluster.x-k8s.io/failure-domain`, per-domain data template, `status.failureDomain`, strict mode coming | None in CAPT (CACPPT can spread, but receives no domains) | **Gap** |
| Remediation | `Metal3Remediation`: power off, `out-of-service` taint or Node deletion with label backup, power on, retry, then hand to the owner | MachineHealthCheck deletes, then full reprovision; CACPPT replaces control plane machines | **Gap** |
| Deprovision cleaning | `automatedCleaningMode` per template (`metadata`/`disabled`), fast-track | Hard power-off only; CABPT `resetOnDelete` (unreleased) | **Gap** (branches exist) |
| Node reuse | `nodeReuse`: same host back to the same KCP or MachineDeployment | CAPT `reuseInstalledImage` (unreleased): skip the re-image entirely | Partial (unreleased) |
| Host selection | `hostSelector` labels and expressions; `unhealthy` annotation excludes a host | Required selectors plus weighted preferences | Ours richer; no exclude marker |
| Claim safety | Known host-stealing bug | Optimistic-lock claim (CAPT); but see the host-layer row on exclusivity | — |
| Metadata and network data | `Metal3DataTemplate`: indexes, labels and annotations, several pools, bonds, VLANs, routes, DNS | One `IPAddressClaim`, one NIC; network config rendered by the `talosmeta` Action from Hardware fields | **Gap** for multi-NIC |
| IPAM provider | Own API + CAPI contract; random allocation; capacity status | CAPI contract (any provider); UniFi provider with fixed-IP and DNS records, capacity status; **release is a no-op** | Defect (section 7) |
| providerID on the Node | CAPM3 patches the Node when there is no cloud provider | `PROVIDER_ID` replaced in the user data; Talos sets it | — |
| Host-to-Node label sync | Opt-in by prefix (`metal3.io/metal3-label-sync-prefixes`) | None | **Gap** |
| Machine addresses | From NIC data, overridable from metadata | One `InternalIP` | Small gap |
| Conditions | `AssociateBareMetalHost`, `Metal3DataReady`, … | `Paused`, `IPAddressClaimed` only | **Gap** |
| Metrics | Custom Prometheus metrics (v1.15 beta) | controller-runtime defaults only | **Gap** |
| Provisioning retry | BMO retries up to 5 times | Failed Workflow is a permanent reconcile error, no condition | **Gap** |
| `clusterctl move` | Explicit block-move and pause annotations | Not specially handled; untested | Unknown |
| Remote host inventory | Hosts must be in the management cluster | `--external-kubeconfig` remote Tinkerbell | **Ours ahead** |
| Multi-tenancy | HostClaim (BMO, alpha), not wired into CAPM3 | None | Neither |

## 5. Host layer: BMO and Ironic compared with Tinkerbell

### 5.1 Lifecycle and safety

| Capability | Metal3 | Tinkerbell fork |
| --- | --- | --- |
| Lifecycle state | 13 provisioning states, conditions (`Provisioned`, `Ready`, `Healthy`, …) | None on `Hardware`; implicit in Workflow state and netboot flags |
| Exclusive consumer | `consumerRef`; the host is "in use" | Nothing stops two Workflows targeting one `Hardware`; CAPT's owner labels are a CAPT convention only |
| Concurrency limit | `PROVISIONING_LIMIT` (20) for network-booted hosts | None |
| Provisioning retry limit | `--max-provisioning-retries` (5) | None; Action `retries` silently dropped (section 7) |
| Detach, externally provisioned, paused | Annotations and `spec.externallyProvisioned` | Workflow `disabled`, netboot `disabled`; `tinkerbell.org/disabled` not enforced |
| Status backup for pivot | `baremetalhost.metal3.io/status` annotation | Not needed: inventory is re-collected |

### 5.2 BMC and power

| Capability | Metal3 | Tinkerbell fork |
| --- | --- | --- |
| BMC types | Redfish (PXE, virtual media, UEFI HTTP), iDRAC, iLO 5, IPMI | Broader: adds Intel AMT, OpenBMC, ASRock Rack, Supermicro, Lenovo, RPC webhook, Home Assistant |
| Desired power state | `spec.online` / `poweredOn` reconciled continuously | Only one-shot Rufio Jobs; `PowerState` condition is observed |
| Reboot request | `reboot.metal3.io[/client]` annotation, soft or hard | Create a Rufio Job by hand |
| TLS verification | Verified unless `disableCertificateVerification` | **Never verified** (section 7) |
| Credential change | Detected by Secret version, host re-registered | Not tracked |
| BMC health | `Healthy` condition from BMC health | Component health collected in inventory, not surfaced as a condition |
| BMC events | `BMCEventSubscription` (Redfish events to a webhook) | None |
| BMC settings (users, NTP, LDAP) | Proposal #747 | None (bmclib has user management; Rufio does not call it) |
| Serial console | Proposal #751, PR #3768 | **SecondStar** (IPMI SOL over SSH), shipped |

### 5.3 Inspection and inventory

The two are close to parity, and ours may be ahead.

| Aspect | Metal3 | Tinkerbell fork |
| --- | --- | --- |
| Methods | In-band (IPA) or fast out-of-band Redfish | In-band (agent, ghw + LLDP) on every Workflow, plus out-of-band via bmclib |
| Refresh | Inspection is a gating state | Refreshed periodically (24 h default) for any BMC bmclib can read |
| Fields Metal3 adds | Accelerator inventory, InfiniBand IDs | GPU and PCI devices, SMART, storage controllers, PSUs, TPMs |

### 5.4 Provisioning

| Capability | Metal3 | Tinkerbell fork |
| --- | --- | --- |
| Image | First-class `image{url, checksum, format}`: raw, qcow2, live-iso, OCI with pull secret | Actions: `image2disk`, `oci2disk`, `qemuimg2disk`, `talos2disk`; checksum is the Action's business |
| Root disk | `rootDeviceHints` (name, size, model, vendor, serial, WWN, rotational) | `storageDevices` list; Talos picks the disk via its install selector |
| Boot mode | UEFI, legacy, UEFI Secure Boot | UEFI, BIOS; no secure boot handling |
| Boot path | PXE/iPXE, virtual media, UEFI HTTP | Same, plus Raspberry Pi and PXELinux/u-boot netboot and patched ISOs |
| Custom deploy | `customDeploy.method` | Tasks are already custom |
| Ramdisk kernel args per host | Not implemented (#2576 open) | `instance.osie.kernelParams`, shipped |
| Ramdisk network config | `PreprovisioningImage` + external image builder | DHCP reservations; static IPAM baked into the ISO |

### 5.5 Disks, RAID, firmware and servicing

| Capability | Metal3 | Tinkerbell fork |
| --- | --- | --- |
| Cleaning | `automatedCleaningMode: metadata` on deprovision | None; no wipe Action exists in either Actions repository |
| RAID | Hardware and software RAID volumes, applied while preparing | None (the v1alpha1 RAID schema was dropped in v1alpha2) |
| BIOS settings | `HostFirmwareSettings` validated against `FirmwareSchema` | None (bmclib has BIOS get/set for some vendors; Rufio does not call it) |
| Firmware updates | `HostFirmwareComponents` (BMC, BIOS, NIC) from URLs | None (bmclib has firmware install for some vendors; Rufio does not call it) |
| Changes on provisioned hosts | Opt-in `HostUpdatePolicy`: on reboot, or on request without reboot | None |
| Extra virtual media on a running host | `DataImage` | Possible with a Rufio Job; no object |

### 5.6 Networking, tenancy and operations

| Capability | Metal3 | Tinkerbell fork |
| --- | --- | --- |
| Switch ports | `BareMetalSwitch` + `HostNetworkAttachment` via networking-generic-switch (beta, off; no UniFi driver) | None; LLDP neighbours already in inventory |
| DHCP | dnsmasq, multi-subnet | Smee: reservation, proxy, auto-proxy, DHCPv6, relay, conduit interface |
| Tenancy | `HostClaim` + `HostDeployPolicy` (alpha) | Namespaces; Policy reference rules |
| Observability | Conditions, events, about twenty metrics including per-operation durations | Hardware and Workflow conditions, Smee and tink metrics, OpenTelemetry tracing, web UI |

## 6. Which features are worth investigating

How each feature was judged:

- Does it address something we have actually hit?
- Does it fit the Workflow and Job model rather than need Ironic's state machine?
- Does it matter for our hardware: Talos everywhere; Intel AMT NUCs, Raspberry Pis, an ASRock Rack board with
  OpenBMC, and Redfish servers?
- What does it cost?

Effort is a rough guess: S is days, M is one to two weeks, L is longer.

### 6.1 Tier 1: investigate next

**1. Failure domains in CAPT.** Metal3 reference: failure domains with per-domain data templates. Effort: S–M. Lives in CAPT.

- *Why:* CACPPT already spreads control plane machines across `Cluster.status.failureDomains` the way KCP does. CAPT
  never publishes any, so a control plane can land on one power circuit or one switch today.
- *What to build:*
  - `TinkerbellCluster.spec.failureDomains` copied to status.
  - A Hardware label naming the domain; reusing Metal3's key `infrastructure.cluster.x-k8s.io/failure-domain` keeps it
    familiar.
  - Hardware selection adds a required match on `Machine.spec.failureDomain`, strict by default, since Metal3 is moving
    to strict.
  - Report `status.failureDomain`.
- *Follow-up:* a per-domain `addressFromPool`, which is our analogue of the per-domain data template and needed when a
  domain is its own VLAN.

**2. Reboot-first remediation.** Metal3 reference: `Metal3Remediation`. Effort: M. Lives in CAPT.

- *Why:* a MachineHealthCheck today means deleting the Machine and re-imaging the host. That is slow, and pointless
  when a power cycle would bring the node back, as with a hung kernel.
- *What to build:* `TinkerbellRemediationTemplate` and `TinkerbellRemediation`, referenced from
  `MachineHealthCheck.spec.remediation.templateRef`. The sequence follows Metal3:
  1. Power off through a Rufio Job. CAPT already does this for a stalled in-place update.
  2. Taint the Node `node.kubernetes.io/out-of-service`.
  3. Power on, and wait for the Node to be Ready within a timeout.
  4. Retry up to a limit.
  5. Then set `OwnerRemediated=False`, which hands the Machine back to its owner. For control plane Machines the owner is
     CACPPT, whose quorum-safe remediation takes over.
- *New dependency:* CAPT needs a workload-cluster client (CAPI's ClusterCache) for the taint.
- *Open question:* whether control plane MachineHealthChecks should use this at all, or only workers.

**3. Deprovision cleaning and node reuse.** Metal3 reference: `automatedCleaningMode` and `nodeReuse`. Effort: S to
finish the branches, S–M for a wipe Task. Lives in CABPT, CAPT and an Action.

- *Why:* a disk that outlives its Machine still holds that cluster's configuration and PKI. `restrictJoin` stops such
  a disk from rejoining; cleaning on release removes what it holds.
- *What to build:*
  - Hardware-test and release CABPT `resetOnDelete` (`feat/reset-on-delete`), the Talos-native wipe.
  - Hardware-test and release CAPT `reuseInstalledImage` (`feat/reuse-installed-image`).
  - For non-Talos images, or when the reset fails, an optional deprovision Task list on TinkerbellMachine that CAPT runs
    before releasing the Hardware, plus a `wipe` Action (`wipefs`, `blkdiscard`).
- *What not to copy:* Metal3's "prefer the same host for the same owner" node reuse matters less to us, because
  upgrades are in place.

**4. Bounded re-provisioning, and Action retries.** Metal3 reference: provisioning retry limit. Effort: S–M. Lives in
CAPT and the Tinkerbell agent.

- *Why:* a transient failure leaves the Machine stuck until a MachineHealthCheck times it out. A pulled image that is
  briefly unavailable is enough.
- *What to build:*
  - On a failed or timed-out Workflow, CAPT recreates it up to N times, with a condition naming the failed Action and
    its message.
  - Separately, make the agent honour Action `retries`, which needs a protocol change (section 7).

**5. CAPT conditions and metrics.** Metal3 reference: CAPM3 conditions and metrics. Effort: S. Lives in CAPT.

- *Why:* today the only way to learn why a machine is not provisioning is to read the Workflow and the Hardware.
- *Conditions:* hardware selected (or why not: no match, all claimed, wrong failure domain), boot Job state, Workflow
  progress and failure, IP address, deleting and power-off, and a v1beta2 `Ready` summary.
- *Metrics:* provisioning duration, claimed and unclaimed Hardware counts, Workflow failures.

### 6.2 Tier 2: worth a design note, depends on need

| # | Feature | Metal3 reference | Sketch | Effort | Depends on |
| --- | --- | --- | --- | --- | --- |
| 6 | Several addresses per machine | `Metal3DataTemplate` networks and pools | `addressesFromPools[]` keyed by interface (MAC or role); one `IPAddressClaim` per entry, written to that NIC's `ipam` fields; `talosmeta` already renders bonds and VLANs from Hardware | M | Whether a storage or other second network is planned |
| 7 | Hardware-to-Node label sync | CAPM3 label sync | Copy Hardware labels with configured prefixes to the Node (workload client, as in item 2); pairs with the planned hardware classifier (C1) so trait labels reach the scheduler | S–M | Classifier plans; reserved prefixes as in CAPM3 #3597 |
| 8 | BIOS and firmware through Rufio | `HostFirmwareSettings`, `HostFirmwareComponents`, `HostUpdatePolicy` | Start read-only: current BIOS settings and component versions in `status.attributes`. Then imperative Rufio Job operations (`biosSettings`, `firmwareInstall`, `bmcReset`) built on bmclib. For provisioned machines, coordinate the reboot through the CABPT in-place hook rather than a policy CRD | L | Which of our BMCs bmclib supports for these (not verified); little value for AMT NUCs and Pis |
| 9 | Power and reboot requests, BMC health | `online`, `reboot.metal3.io`, `Healthy` | A `bmc.tinkerbell.org/reboot` annotation on Hardware that Rufio turns into a Job; a `Healthy` condition from the component health already collected. Item 2 can build on the same path | S | — |
| 10 | Exclusive use of Hardware | `consumerRef` | A consumer field or label on Hardware that tink-server honours for auto-enrollment, and a Workflow admission check. The runtime-extensions repo already has a mandatory Workflow-create webhook to extend | S–M | Whether that webhook is deployed |

### 6.3 Tier 3: watch, or revisit on demand

- **Switch-port automation.** Metal3's networking service has no UniFi driver. LLDP neighbours are already in our
  inventory, and we maintain go-unifi, so a UniFi port-profile controller (VLAN per host role) is feasible. It is novel
  work rather than a port.
- **Control plane endpoint from an IPAM pool** (Metal3 #723). Small, but our VIP handling is already settled
  (talos-vip-watcher).
- **Secure boot.** Talos has Secure Boot images. This needs bmclib support per vendor and enrolled keys.
- **Redfish event subscriptions.** Faster failure detection than polling, but needs a receiving endpoint. Smee's HTTP
  server could host it.
- **Provisioning concurrency limit.** Only matters for large simultaneous rollouts.
- **Adopting running machines** (Metal3 `externallyProvisioned`). Relevant only if bringing existing nodes under Cluster
  API becomes a goal again.
- **Multi-tenancy** (HostClaim). Single owner today.
- **RAID.** Little use on our hardware.
- **Extra virtual media on a running host** (`DataImage`). A Rufio Job does it.

### 6.4 Not worth pursuing

- **Ironic, IPA or IrSO.** The Workflow model and single binary cover what we use them for.
- **Fast out-of-band inspection.** We already collect out-of-band inventory continuously.
- **Per-host ramdisk kernel arguments and a serial console.** We already ship both.
- **Random IP allocation.** No problem it solves for us.
- **A `HostOperation` CRD.** Rufio Jobs and Workflows are already imperative operations.
- **Node patching for providerID.** The `PROVIDER_ID` replacement works with Talos.

## 7. Defects found in our stack

These came out of reading our code for the inventory. They stand on their own, independent of Metal3.

| # | Where | Defect | Evidence |
| --- | --- | --- | --- |
| 1 | Rufio | **BMC TLS is never verified.** `Hardware.spec.bmc.connection.insecureTLS` is only copied during API conversion; nothing calls bmclib's `WithSecureTLS`, and bmclib defaults to `InsecureSkipVerify: true`. | `git grep InsecureTLS` / `WithSecureTLS`; bmclib `internal/httpclient/httpclient.go` |
| 2 | tink agent | **Action `retries` are dropped.** The gRPC transport sets `Retries: 0`, so every Action runs once whatever the Task says. | `tink/agent/internal/transport/grpc/grpc.go:53` |
| 3 | Tinkerbell | **`tinkerbell.org/disabled` is not enforced.** `IsDisabled` has no caller outside its own package, though the docs call it a master switch. | `pkg/constant/annotations.go` |
| 4 | tink agent | An Action without `timeoutSeconds` gets a zero deadline and times out at once. Known since 2026-11. | `tink/agent/agent.go` |
| 5 | UniFi IPAM | **`ReleaseAddress` is a no-op**, so fixed-IP client records and local DNS records outlive their claims. | `ipaddressclaim_controller.go` |
| 6 | CAPT | A failed or timed-out Workflow returns the same error on every reconcile, with no condition and no retry. | `controller/machine/scope.go` |
| 7 | Docs | Several are stale. Tinkerbell docs still show v1alpha1 shapes, and `templating.md` uses `.hardware.spec.attributes.arch` (the field is `spec.arch`). The runtime-extensions `architecture.md` says the repo registers no hooks, but it registers three kinds. The UniFi README describes username/password auth, but the code uses an API key. | Files named |

## 8. Open questions for the owner

1. Do failure domains map to something physical here (PDU circuit, switch, rack), and should a domain imply a separate
   IP pool?
2. Should remediation apply to control plane machines, or only to workers, leaving control planes to CACPPT?
3. Which BMCs would firmware and BIOS management have to cover? That decides whether item 8 is worth its cost.
4. Is a second network (storage, management VLAN) planned? That decides item 6.
5. Which runtime-extensions components are deployed? That decides where items 7 and 10 belong.
6. Should any of this be offered upstream to Tinkerbell and CAPT, or stay in the forks?

Revision 2 answers what the deployment configuration can answer (9.4) and lists what is still open (9.6).

## 9. Revision 2: progress, verified claims and what next

Revision 1 ranked the features. Since then its Tier 1, two Tier 2 items and most defects were built. This revision
records that, checks the claims revision 1 left unverified, answers the open questions the deployment configuration can
answer, and ranks what is left. Sources were read at: CAPT `feat/metal3-parity` `c57f07b`, the Tinkerbell fork
`v1alpha2-migration` `d5469733`, bmclib `91650ff76c1a` (the fork pins its descendant `a526f8bda833`, which differs only
in Redfish boot-device code), both actions repositories, the runtime-extensions repository, and the deployment
Terraform. Nothing was run against a cluster or a BMC.

### 9.1 Built since revision 1

None of this is released or deployed. The cluster still runs CAPT v0.10.1, CABPT v0.10.4, CACPPT v0.11.1, Tinkerbell
v0.28.8 and the UniFi provider v0.5.2.

| Revision 1 item | What was built | Where | State |
| --- | --- | --- | --- |
| 1. Failure domains | `TinkerbellCluster.spec.failureDomains` copied to status; Hardware label `infrastructure.cluster.x-k8s.io/failure-domain`; strict match on `Machine.spec.failureDomain`; `status.failureDomain` | CAPT `feat/metal3-parity` | Unreleased |
| 2. Reboot-first remediation | `TinkerbellRemediation` and its template: power cycle through Rufio Jobs, `out-of-service` taint, wait for the Node, retry, then `OwnerRemediated=False` | CAPT `feat/metal3-parity` | Unreleased |
| 3. Deprovision cleaning and node reuse | `TinkerbellMachine.spec.deprovision` Tasks run before the Hardware is released; a failure quarantines the Hardware. CABPT `resetOnDelete` and CAPT `reuseInstalledImage` rebased; CABPT absorbs `spec.deprovision` changes in place | CAPT `feat/metal3-parity`; CABPT `feat/reset-on-delete`, `feat/allow-deprovision`; CAPT `feat/reuse-installed-image` | Unreleased; no wipe Action (9.3.2) |
| 4. Bounded re-provisioning | `--max-provisioning-attempts` (default 3) and `status.provisioningAttempts`; a Workflow that failed after all its Actions succeeded is never re-imaged | CAPT `feat/metal3-parity` | Unreleased |
| 5. Conditions and metrics | `HardwareSelected`, `Provisioned`, `Deleting` and a v1beta2 `Ready` summary; six `capt_*` metrics | CAPT `feat/metal3-parity` | Unreleased |
| 7. Hardware-to-Node label sync | `nodeLabelSync` by prefix, through CAPI's ClusterCache | CAPT `feat/metal3-parity` | Unreleased |
| 9. Reboot requests, BMC health | `bmc.tinkerbell.org/reboot` annotation, turned into exactly one Rufio Job; a `Healthy` condition on Hardware, absent when nothing reports health | Tinkerbell `v1alpha2-migration` | Pushed, unreleased |
| Defect 1, BMC TLS | `--rufio-verify-bmc-tls` and `--rufio-bmc-ca-file`, off by default; a verified connection never falls back to IPMI or AMT | Tinkerbell `v1alpha2-migration` | Pushed, unreleased |
| Defect 2, Action retries | `retries` carried to the agent (protocol field 13) | Tinkerbell `v1alpha2-migration` | Pushed, unreleased |
| Defect 3, `tinkerbell.org/disabled` | CAPT never selects disabled Hardware, or Hardware whose deprovision failed | CAPT `feat/metal3-parity` | Tinkerbell itself still ignores it |
| Defect 4, zero timeout | No deadline when `timeoutSeconds` is 0 | Tinkerbell `v1alpha2-migration` | Pushed, unreleased |
| Defect 5, UniFi release | `IPPool.spec.releasePolicy: Retain` (default) or `ClearReservation`; never deletes the client record | UniFi `feat/release-policy` | Unreleased |
| Defect 6, failed Workflow | As item 4 | CAPT `feat/metal3-parity` | Unreleased |
| Defect 7, stale docs | `templating.md` uses `spec.arch`; new CAPT docs on machine lifecycle, failure domains, remediation and deprovisioning; Rufio BMC TLS doc | CAPT, Tinkerbell | The runtime-extensions `architecture.md` and the UniFi README (username and password) are still stale |

The Tinkerbell fork also gained, on the same branch, a NoCloud `network-config` built from the Hardware's static
addresses, which is unrelated to Metal3.

### 9.2 Known limits of what was built

- Nothing has run on hardware: the remediation power cycle, deprovision Workflows and the reboot annotation most need it.
- `TinkerbellMachine.status.failureDomain` is informational. CAPI v1.12 reads only `spec.failureDomain`.
- CAPT metrics can double count when the controller's cache is stale.
- `Healthy` keeps its last value while the BMC is unreachable or inventory collection is off.
- Action retries: the Kubernetes agent runtime can pick up the previous attempt's failed Job, and containerd leaves failed
  containers behind.
- Reboot Jobs are not serialized with other Jobs for the same BMC.
- With TLS verification on, Intel AMT works only when `preferredOrder` names it, and Rufio does not use bmclib's
  certificate pinning (`WithPinnedCert`) for AMT's self-signed certificates.
- Unknown: whether UniFi's duplicate fixed-IP check counts a disabled reservation.

### 9.3 Claims revision 1 left unverified

#### 9.3.1 What our BMCs can do through bmclib

Revision 1 said bmclib "has BIOS get/set and firmware install for some vendors". At `91650ff76c1a`, by provider:

| Operation | Providers that implement it | Rufio today |
| --- | --- | --- |
| Power, boot device | All; Intel AMT boot device is one-shot only; RPC and Home Assistant are power only | Job operations |
| Virtual media | Redfish; Intel AMT partially (UEFI HTTPS boot; IDE-R/USB-R are not in bmclib) | Job operation |
| Inventory | Redfish, OpenBMC, ASRock Rack, Supermicro, Dell; Intel AMT partially | Periodic inventory |
| BMC reset | Redfish, OpenBMC, ASRock Rack, IPMI, Supermicro, Dell | **Not exposed** |
| BIOS settings get, set, reset | Redfish, Supermicro, Dell (and Lenovo). Not OpenBMC's own provider, not AMT, not IPMI | Not exposed |
| Secure boot | Redfish, Supermicro, Dell | Not exposed |
| Firmware install | Vendor-specific: Dell, Supermicro, ASRock Rack, Lenovo; OpenBMC for BIOS and BMC images only. **Not generic Redfish** | Not exposed |
| BMC users | Redfish; partial on AMT (admin password), ASRock Rack, IPMI (read) | Not exposed |
| RAID | **None** | — |
| Redfish event subscriptions | **None** | — |

For our fleet (9.4):

- **Intel AMT** offers power, one-shot boot, HTTPS boot and inventory. No BIOS, firmware, secure boot or BMC reset.
- **IP-KVMs that speak Redfish**, such as the NanoKVMs in front of several workers, switch power. They cannot change the
  host's BIOS or firmware, whatever the protocol offers.
- **OpenBMC on the X570D4I-2T** offers power, BMC reset, inventory and BIOS or BMC firmware install. The generic Redfish
  operations (BIOS settings, secure boot, virtual media) are unverified on its bmcweb. bmclib's BIOS read returns an empty
  result, without an error, for a system path it does not recognise.

Effort to expose more in Rufio. Adding a Job operation touches the operation type and its exactly-one rule, the
dispatch, the completion check (which only polls power today) and the generated CRD.

- BMC reset: S.
- BIOS settings read into Hardware status: M.
- BIOS set, which needs a reboot and a verification: M.
- Firmware install: L, vendor-specific, with ten-minute deadlines and a local image.

#### 9.3.2 A wipe Action

- No dedicated wipe Action exists in either actions repository.
- `rootio wipe` zeroes the first GiB of every disk named in `metadata.json`.
- CAPT's test fixture refers to `quay.io/tinkerbell/actions/wipe:latest`, which nothing builds.
- A deprovision Task can wipe today with a generic image (util-linux, `wipefs -a` and `blkdiscard`), ranging over the
  Hardware's `storageDevices`. The docker and containerd agent runtimes run privileged; the Kubernetes runtime does not.
- A dedicated Action is S: a static Go binary that clears the first and last MiB and issues a discard, built like
  `talos2disk`.
- Main risk: erasing the boot medium. It needs an explicit device list or a deny-list.

#### 9.3.3 `clusterctl move`

Revision 1 marked this Unknown. The deployment's bootstrap-from-scratch mode runs `clusterctl move` from a temporary
cluster (9.4), so it matters.

- CAPT sets no `clusterctl.cluster.x-k8s.io/move` or `block-move` labels. Its Cluster-owned objects (TinkerbellCluster,
  TinkerbellMachine, the IPAddressClaims it owns) move through owner references.
- Hardware, Workflows, Tasks and bmc Jobs stay where Tinkerbell runs. CAPT finds them by name and namespace labels, so
  those links survive a move.
- **Breaks:**
  - When Tinkerbell runs in the same cluster, CAPT makes the TinkerbellMachine the controller owner of its Workflows and
    Tasks. After a move, the garbage collector in the source cluster can delete a Workflow still in progress.
  - No `block-move` is set while provisioning, so a move can land mid-Workflow.
  - `status` does not travel. `provisioningAttempts` resets, which grants extra retries. Readiness comes back from the
    Hardware's `provisioned` annotation.
- Unverified: whether `TinkerbellRemediation` objects and the IPAM pools move. A `clusterctl move --dry-run` on kind
  answers it.
- Effort M: `block-move` while a Workflow runs, labels instead of owner references for Tinkerbell objects, a kind
  end-to-end test, and docs.

#### 9.3.4 Exclusive use of Hardware

- Workflows come from CAPT, from tink auto-enrollment and by hand.
- Nothing ensures one active Workflow per Hardware. When an agent has several, tink-server serves the first Pending or
  Running one it lists.
- CAPT's claim is exclusive among CAPT machines (an optimistic-lock patch on the owner label). That is not Workflow
  exclusivity.
- The runtime-extensions Workflow gate:
  - It checks only that a CAPT-created Workflow names a Hardware with an operating system.
  - It is registered for `tinkerbell.org/v1alpha1` with `matchPolicy: Equivalent`. That works while `v1alpha1` is still
    served, because the API server converts `v1alpha2` requests for it.
  - Once `v1alpha1` is removed, the rule matches nothing and the gate stops silently. This is inferred from the
    configuration, not tested.
- Design, M: a create-time check in tink, or in the gate after porting it to `v1alpha2`, that refuses a second
  non-terminal Workflow for the same Hardware unless it has the same owner. Enrollment checks the same rule.
- Main risk: a stale lock that wedges a Hardware.

#### 9.3.5 Smaller host-layer items

| Item | Today | Where it would live | Effort |
| --- | --- | --- | --- |
| Desired power state (Metal3 `online`) | Rufio's Hardware reconciler only observes | A Hardware field that Rufio enforces through Jobs | S–M; conflicts with CAPT's own power handling and `reuseInstalledImage` |
| Provisioning concurrency limit | None | A CAPT flag checked before creating a Workflow | S; little value for eight machines |
| BMC credential change | Already picked up at the next poll; no Secret watch | A Secret watch mapped to Hardware | S |

#### 9.3.6 Several addresses per machine

- CAPT claims one address per machine, for the primary interface, and writes one IPv4 and one IPv6 per MAC.
- `talosmeta` already renders several interfaces, bonds and one VLAN per address.
- The change is M: a list of pool references keyed by interface (MAC, role or index), a claim per entry, and an
  aggregate condition. Roles need a Hardware labelling convention that does not exist yet.
- Worth it only with a second network (9.4).

### 9.4 What the deployment configuration answers

From the deployment Terraform, read only. The configuration is not proof of what runs.

- **Fleet:**
  - Three arm64 control plane machines and three amd64 workers, all reached through Redfish endpoints; several of the
    workers sit behind NanoKVMs.
  - One amd64 worker with Intel AMT (NUC 15).
  - One amd64 worker with OpenBMC (X570D4I-2T).
  - No IPMI, RPC or Home Assistant BMC is configured. All boot UEFI.
- **Failure domains (question 1):** nothing records a physical grouping. One PDU and one power strip have generically
  named outlets, and one IP pool serves every machine. Failure domains have nothing to map to yet.
- **Remediation (question 2):**
  - The control plane MachineHealthCheck never remediates (`unhealthyLessThanOrEqualTo: 0`); CACPPT's own remediation
    settings are configured.
  - Worker checks remediate one at a time by replacing the Machine, which re-images it.
  - `TinkerbellRemediation` would slot into the worker checks' `remediation.templateRef`.
- **BMC coverage (question 3):** see 9.3.1. Only the OpenBMC board could use BIOS or firmware management.
- **Second network (question 4):** none today. The X570D4I-2T's second 10 GbE port is cabled but held down. A NAS VLAN
  appears only in a comment.
- **Runtime extensions (question 5):** no Terraform workspace deploys them, so whether they run cannot be told from
  configuration. The chart enables the Workflow gate by default.
- **Pivot:** an optional bootstrap mode (off by default) builds a temporary cluster, installs the first control plane,
  then runs `clusterctl init` and `clusterctl move`. Day-to-day operation uses no move.
- **Feature gates:** InPlaceUpdates, RuntimeSDK, MachinePool and ClusterTopology are on, as the in-place work needs.

### 9.5 What to investigate next

**Tier 1, next:**

1. **Hardware-test and release what was built** (S–M). One worker of each BMC type: a remediation power cycle, a
   deprovision Task, a reboot annotation and a forced Workflow failure. Then release CAPT, the Tinkerbell fork, the
   UniFi provider and CABPT, and point the worker MachineHealthChecks at a `TinkerbellRemediationTemplate`.
2. **A `wipe` Action and an example deprovision Task** (S). This completes revision 1's item 3. Default to an explicit
   device list.
3. **BMC reset as a Rufio Job operation** (S). The providers we use support it. It is the step before cutting power at
   the PDU when a BMC misbehaves but still answers, and remediation can use it when `Healthy` is false.
4. **Make `clusterctl move` safe for CAPT** (M), because the pivot bootstrap uses it: `block-move` while a Workflow runs,
   label-only links to Tinkerbell objects, and a dry-run test that includes the new remediation objects.

**Tier 2, when the condition is met:**

5. **Port the runtime-extensions Workflow gate to `v1alpha2`** (S), if the extensions are deployed. Do it before
   `v1alpha1` stops being served.
6. **One active Workflow per Hardware** (M), after item 5.
7. **Several addresses per machine** (M), if the second network goes ahead.
8. **A Secret watch for BMC credentials** (S). Small, but only a convenience.

**Dropped or deferred, with the reason:**

- **BIOS settings and firmware through Rufio.** Our BMCs cannot do it (9.3.1). Revisit only for the OpenBMC board, and
  only after confirming its bmcweb exposes BIOS attributes, starting read-only.
- **RAID and Redfish event subscriptions.** bmclib has neither.
- **Desired power state.** It conflicts with CAPT's own power handling, and nothing needs it today.
- **A provisioning concurrency limit.** It is irrelevant at this fleet size.
- **Configuring failure domains.** They are built, but there is no physical grouping to express.

### 9.6 Questions still for the owner

1. Which machine of each BMC type can be used for the hardware test in 9.5, item 1?
2. Should remediation start with workers only? The control plane check never remediates today.
3. Are the runtime extensions deployed? That decides items 5 and 6.
4. Is a second network wanted on the X570D4I-2T (its held-down 10 GbE port, the NAS VLAN)? That decides item 7.
5. Is there a physical grouping (PDU against power strip, switch) worth expressing as failure domains?
6. Revision 1's question 6 stands: upstream, or the forks only?

## 10. After revision 2: what was built next

Every item of section 9.5 that does not need hardware, a release or an owner decision is now built, on local
branches. Nothing below is pushed, released or tried on hardware. A runbook for the hardware test and the
releases is in [2026-12-03-metal3-parity-test-and-release.md](2026-12-03-metal3-parity-test-and-release.md).

### 10.1 Built

| 9.5 item | What was built | Where |
| --- | --- | --- |
| 2. `wipe` Action | A static Go Action: discards each disk named in `DEST_DISKS` and zeroes the first and last MiB of every partition and of the disk. Before writing anything it opens every disk and partition exclusively, so the kernel refuses one that is in use anywhere on the host, and it also refuses a disk that is read-only, a partition, or held by device-mapper, LVM, md or crypt. `DRY_RUN` runs the checks and logs the plan. CAPT's deprovisioning doc shows it | actions `feat/wipe`; CAPT docs |
| 3. BMC reset | Built, then dropped on 2026-12-07: upstream's `v1alpha2` bmc `Operation` has no BMC reset (its `power` values all act on the host), and the fork keeps to upstream's operations. A misbehaving BMC is still recovered at its PDU outlet | none |
| 4. `clusterctl move` | Owner references released while the Cluster is paused, behind `block-move` (10.2); remediation progress kept in an annotation; the remediation template CRD labelled for move | CAPT `feat/metal3-parity` |
| 5. Gate on `v1alpha2` | The Workflow gate decodes `v1alpha2` Workflows and is registered for them; the `v1alpha1` path still works | runtime-extensions `feat/workflow-gate-v1alpha2` |
| 6. One Workflow per Hardware | A Workflow waits, with condition `Queued`/`WaitingForWorkflow`, while an older unfinished Workflow uses the same Hardware, before its boot options can power cycle the machine. A Workflow that has started always holds its Hardware; one that cannot render does not. tink-server serves a Running Workflow first; enrollment skips busy Hardware | Tinkerbell `feat/workflow-fifo-per-hardware` |
| 8. Secret watch | A changed BMC credentials Secret reconciles the Hardware, bmc Machines and Jobs that use it at once | Tinkerbell `feat/rufio-metal3-parity` |

The known limits of section 9.2 that had a fix in code are fixed too:

| Limit | Fix | Where |
| --- | --- | --- |
| Metrics double count | A Workflow's outcome is counted only when CAPT's optimistic-lock patch marking it `capt.tinkerbell.org/counted` lands; without `patch` on Workflows the metric is skipped and nothing else stops | CAPT `feat/metal3-parity` |
| `Healthy` keeps its last value | Unknown, with a message starting `BMCUnreachable`, when the BMC cannot be read; removed when inventory collection is off | Tinkerbell `feat/rufio-metal3-parity` |
| Action retries | A distinct Kubernetes Job per attempt; containerd discards failed attempts that are retried | Tinkerbell `fix/agent-action-retries` |
| Reboot Jobs not serialized | A BMC's Jobs run one at a time, oldest first; a waiting Job has condition `Queued` | Tinkerbell `feat/rufio-metal3-parity` |
| AMT and TLS verification | Optional `intelAMT.pinnedCertSHA256`, which requires `hostScheme: https`; a pinned AMT connection works with verification on | Tinkerbell `feat/rufio-metal3-parity` |
| Stale docs | The runtime-extensions `architecture.md` names the hooks it registers; the UniFi README describes the API key | runtime-extensions, UniFi |

### 10.2 What the work found

- **`clusterctl move` waits only about two minutes** for `block-move` to go after it pauses the Cluster, then
  fails. A provider cannot hold a move until a Workflow finishes. CAPT therefore keeps owner references in
  normal operation, so a force-removed machine still has its objects garbage-collected, and drops them once
  the Cluster is paused. Tinkerbell keeps running the Workflow, and the moved machine follows it by name.
- **A MachineHealthCheck's remediation template would stay behind.** clusterctl moves an object only through
  an owner chain to a Cluster, or with the `clusterctl.cluster.x-k8s.io/move` label on it or its CRD. The
  template has no owner.
- **The deployment's pivot already covers what CAPT cannot.** The `capi` Terraform provider pauses the
  Cluster, lets in-flight Workflows finish, moves, then applies the IPAM pool and the Hardware again on the
  new cluster, Hardware that CAPT installed carrying CAPT's `provisioned` marker.
- **The Workflow gate still needs `v1alpha1` Hardware.** It checks the operating system metadata, which
  exists only on `v1alpha1` Hardware: `v1alpha2` keeps it only in its conversion annotation. Once `v1alpha1`
  stops being served, the gate and the image resolver both break. Since the Talos image now reaches Workflows
  through the Hardware's user data (2026-11), the gate may no longer be needed at all.
- **clusterctl deletes before it strips finalizers.** In Cluster API v1.12.5 the source object gets the
  `clusterctl.cluster.x-k8s.io/delete-for-move` annotation and is deleted while its finalizers are still there,
  so a provider's delete path runs during a move. CAPT's remediation now skips its cleanup in that case, so the
  Node keeps the `out-of-service` taint the moved remediation relies on.
- **The Kubernetes agent runtime already deleted each attempt's Job.** The retry problem showed only when
  that delete failed or timed out.

### 10.3 Review

Two independent reviews read every branch of this section. They found no critical bug and ten important ones,
all fixed with a failing test first. One of them, in the BMC reset's completion check, went away with the
operation:

- `wipe` trusted the container's own mount table, which misses host mounts and btrfs or ZFS: now the exclusive
  opens above.
- An AMT pin over plain `http` sent commands unencrypted: now the pin requires `https`.
- A started Rufio Job whose connection never resolved blocked its BMC's queue for good: now it fails after the
  operation timeout.
- An agent restarted during attempt 2 or later left that attempt's Job running beside a new one: now it adopts it.
- A started Workflow could be overtaken, and a Workflow that never renders blocked its Hardware forever. `Queued`
  also stayed set after a Workflow started.
- In CAPT, a failed count stopped provisioning retries and deprovisioning when the Workflow could not be patched,
  and an Escalated remediation moved by clusterctl never got its Machine replaced.

Smaller fixes went in with them: the order in which CAPT records and releases ownership, listing the objects to
release without the cache, counting a success before marking the Hardware, a cap on `ZERO_MIB`, and the README's
note that by-id disk paths need the host's `/dev` in the container. Left as they are, all unlikely on this fleet:
two Jobs in different namespaces created in the same second are not ordered; containerd keeps no artifacts when an inner deadline ends the
retries; `wipe` refuses `/dev/mapper` and md devices only through their holders; the gate chart states no minimum
Tinkerbell version; enrollment ignores a disabled Workflow that has started.

### 10.4 What is left

- **The hardware test and the releases** (9.5 item 1), by the runbook.
- **Several addresses per machine** (9.5 item 7), only if the second network goes ahead.
- **Not built, by decision:** BIOS settings and firmware, RAID and event subscriptions, desired power state, a
  provisioning concurrency limit (9.5). The BMC reset operation was built and dropped (10.1).
- **Still unknown:** whether UniFi's duplicate fixed-IP check counts a disabled reservation; it needs the
  controller.

Questions for the owner, adding to 9.6:

7. Is the Workflow gate still needed with `v1alpha2`, now that the image reaches Workflows through user data?
   If it is, where should a `v1alpha2` Hardware carry its operating system: an annotation, or a new field?
8. The AMT certificate pin also applies with `insecureTLS: true`. Is that the behaviour you want?

## 11. Revision 4: released, and what is left

### 11.1 Releases

| Component | Release | Carries |
| --- | --- | --- |
| Tinkerbell fork | v0.29.0, api v0.29.0 (2026-12-14) | The Rufio, agent and Workflow items of sections 9 and 10, on upstream's `v1alpha2` shape |
| actions fork | `main` (2026-12-16) | The `wipe` Action, published as `ghcr.io/tinkerbell-community/actions/wipe` |
| CAPT | v0.13.0 (2026-12-16) | The Cluster API items of sections 9 and 10, `reuseInstalledImage`, machine pools |
| CABPT | v0.12.0 (2026-12-16) | `deprovision` and `reuseInstalledImage` changed in place, `resetOnDelete`, machine pool members |
| CACPPT | v0.12.0 (2026-12-13) | Restricted join |
| UniFi IPAM | v0.6.0 (2026-12-16) | `releasePolicy` |

The runbook lists what was checked before the release and what the hardware test covers.

### 11.2 Built since revision 3

- **`reuseInstalledImage`**, ported to the `v1alpha2` shape of Tinkerbell v0.29.0. With CABPT's `resetOnDelete`, a
  worker's Hardware is powered back on instead of re-imaged when its disk still has the image the new machine
  would install. See [QUICK-START.md](../QUICK-START.md).
- **Machine pools**: `TinkerbellMachinePool` and its template. A pool creates one TinkerbellMachine per replica,
  Cluster API creates a Machine for each, and the pool replaces a replica that is unhealthy or was created from an
  older configuration, one at a time. No bare metal provider surveyed (CAPM3, MAAS, Sidero, the upstream
  Tinkerbell provider) implements machine pools. See [MACHINEPOOLS.md](../MACHINEPOOLS.md).
- **`deprovision` and `reuseInstalledImage` on a pool** are copied to its replicas in place, since neither is read
  before a replica is deleted.

### 11.3 Decided

- **The Workflow gate (question 7) is not ported to `v1alpha2`.** It compared a Workflow with the operating system
  block of a `v1alpha1` Hardware. Nothing writes that block any more, the image reaches Workflows through user
  data, and the gate as it stood would refuse every Workflow CAPT v0.12.0 and later create, because they name their
  Hardware in `tasks[].target.hardwareRef`. A local branch of the runtime-extensions repo removes the gate; it
  is not pushed.

### 11.4 What is left

- **The hardware test**, by the runbook. Machine pools, `reuseInstalledImage` and `resetOnDelete` are not in its
  table yet; its section 5 says what to add.
- **Upgrading the cluster** to CAPT v0.13.0, CABPT v0.12.0 and the UniFi provider v0.6.0.
- **Several addresses per machine** (9.5 item 7), only if the second network goes ahead.
- **Questions 1 to 6 and 8** stand.
- **Still unknown:** whether UniFi's duplicate fixed-IP check counts a disabled reservation; it needs the
  controller.
