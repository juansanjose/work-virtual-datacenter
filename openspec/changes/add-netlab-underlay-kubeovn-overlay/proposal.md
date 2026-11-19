# Proposal

## Why

The lab needs a datacenter network in which Kubernetes workloads depend on an independently routed fabric. Netlab will define the underlay and Kube-OVN will provide the workload overlay, allowing routing, isolation and failures to be exercised together.

## What Changes

- Define a reproducible Netlab two-tier Clos fabric aligned with NVIDIA Cumulus Ethernet routing guidance (eBGP unnumbered, shared spine ASN, unique leaf ASNs and ECMP) and explicitly attach Kubernetes node data interfaces to its leaf access segments.
- Route Kube-OVN VXLAN tunnel traffic over that fabric, with separate management connectivity and evidence that no host bridge or management network bypasses the fabric.
- Add two KubeVirt guest VMs pinned to workers on different leaves and prove their traffic traverses VXLAN tunnels over the fabric.
- Add tenant networks, controlled north–south egress, MTU validation, failure exercises, telemetry and acceptance receipts.
- Stage work into inventory, fabric, node attachment, overlay and independent acceptance batches; retain existing operator approval and deployment boundaries.

## Capabilities

### New Capabilities

- `datacenter-underlay`: routed Netlab fabric, workload attachment, isolation from management, reproducibility and failure behavior.
- `datacenter-overlay`: Kube-OVN workload networking whose inter-node transport depends on the fabric, tenant isolation and end-to-end acceptance.

### Modified Capabilities

None. Existing Fabric A and Fabric B, the FRR reference pair and the Fabric B EVPN exercise remain separate. This change adds an isolated topology for Kube-OVN transport.

## Impact

The first implementation batch adds only an offline Netlab topology, validation and a runbook under `network/netlab/kubeovn-fabric/`. Live resource placement, attachment, allocation and rollout are later work constrained by a fresh inventory.
