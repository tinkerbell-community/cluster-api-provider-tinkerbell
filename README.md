# Cluster API Provider Tinkerbell

[![Go Reference](https://pkg.go.dev/badge/github.com/tinkerbell/cluster-api-provider-tinkerbell.svg)](https://pkg.go.dev/github.com/tinkerbell/cluster-api-provider-tinkerbell)
[![CRD - reference](https://img.shields.io/badge/CRD-reference-2ea44f)](https://doc.crds.dev/github.com/tinkerbell/cluster-api-provider-tinkerbell)
[![Go Report Card](https://goreportcard.com/badge/github.com/tinkerbell/cluster-api-provider-tinkerbell)](https://goreportcard.com/report/github.com/tinkerbell/cluster-api-provider-tinkerbell)

<a href="https://kubernetes.io"><img src="https://github.com/kubernetes/kubernetes/raw/master/logo/logo.png"  height="100"></a>
<a href="https://tinkerbell.org"><img src="https://raw.githubusercontent.com/tinkerbell/artwork/main/Tinkerbell-Logo-Landscape-Dark.png" height="100"></a>

Kubernetes-native declarative infrastructure for Kubernetes clusters using Tinkerbell.

## What is the Cluster API Provider Tinkerbell

The [Cluster API](https://cluster-api.sigs.k8s.io) brings declarative, Kubernetes-style APIs to Kubernetes
cluster creation, configuration and management.

The API itself is shared across multiple cloud providers allowing for true hybrid
deployments of Kubernetes, both on-premises and off.

## Quick Start

See the [Quick Start](docs/QUICK-START.md).

## Tinkerbell

CAPT requires Tinkerbell from [tinkerbell-community](https://github.com/tinkerbell-community/tinkerbell)
with `v1alpha2`: it reads and writes Hardware, Workflows, Tasks and bmc Jobs as `v1alpha2`, and
provisions machines from `v1alpha2` Tasks only. A Tinkerbell `v1alpha1` Template is accepted
through CAPT's deprecated `v1beta1` API version, whose conversion webhook turns it into Tasks. See
[docs/COMPATIBILITY.md](docs/COMPATIBILITY.md#tinkerbell).

## IPAM

Machines can take their address from a Cluster API IPAM pool. See [docs/IPAM.md](docs/IPAM.md).

## Machine pools

A Cluster API `MachinePool` can provision its replicas on Tinkerbell Hardware through a
`TinkerbellMachinePool`. See [docs/MACHINEPOOLS.md](docs/MACHINEPOOLS.md).

## Operations

- [Machine lifecycle](docs/MACHINE-LIFECYCLE.md): conditions, retried provisioning, Hardware quarantine and metrics.
- [Failure domains](docs/FAILURE-DOMAINS.md): spreading machines across racks or power circuits, and copying Hardware labels to Nodes.
- [Interruptible machines](docs/INTERRUPTIBLE.md): keeping Hardware that can be taken back for the machines that ask for it.
- [Cluster autoscaler](docs/AUTOSCALING.md): what the machine template reports so that a node group can scale up from zero.
- [Remediation](docs/REMEDIATION.md): power cycling an unhealthy machine through its BMC before replacing it.
- [Deprovisioning](docs/DEPROVISIONING.md): wiping Hardware when its machine is deleted.
- [Moving clusters](docs/CLUSTERCTL-MOVE.md): what `clusterctl move` takes along, and how CAPT keeps it from deleting Workflows.

## Kubernetes versions with published Images

Pre-built images are pushed to the [GitHub Container Registry](https://github.com/orgs/tinkerbell/packages?repo_name=cluster-api-provider-tinkerbell). We currently publish images for [Ubuntu 18.04](https://github.com/tinkerbell/cluster-api-provider-tinkerbell/pkgs/container/cluster-api-provider-tinkerbell%2Fubuntu-1804) and [Ubuntu 20.04](https://github.com/tinkerbell/cluster-api-provider-tinkerbell/pkgs/container/cluster-api-provider-tinkerbell%2Fubuntu-2004).

## Compatibility

See [docs/COMPATIBILITY.md](docs/COMPATIBILITY.md) for details on version compatibility with Cluster API, contract versions, and what changed between releases.

## Current state

See the [release docs](https://github.com/tinkerbell/cluster-api-provider-tinkerbell/releases) for each version to find details on features and CAPI compatibility.

See [docs/README.md](docs/README.md) for more information on setting up a development
environment.
