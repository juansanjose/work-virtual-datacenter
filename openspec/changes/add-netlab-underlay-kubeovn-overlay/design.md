# Design

## Context

The repository documents SONiC Fabrics A and B, a separate FRR reference pair and a Fabric B EVPN exercise. See `docs/fabric-b.md`, `docs/fabric-b-overlay.md` and `docs/fabric-cluster-link.md`. Preserve their topology and live state. The first batch models a separate FRR Clos under `network/netlab/kubeovn-fabric/` and validates its generated configuration offline. Its addresses are examples and must be checked against the lab before rollout. A read-only r640 probe found Proxmox tooling and host KVM; guest placement, nested KVM and CNI state still require verification.

## Goals / Non-Goals

Goals: independently routed fabric transport, explicit node attachment, observable dependency of overlay on underlay, tenant isolation and reproducible failure exercises.

Non-goals: production capacity or hardware-failure claims from one physical host, external BGP peering, leaf EVPN/VXLAN, SR-IOV, hardware offload, IPv6 workload addressing or a highly available Kubernetes control plane in the first milestone. These can be separate revisions.

## Decisions

### Topology and routing

Proposed baseline: two FRRouting spines, two FRRouting leaves, and four routed leaf–spine links forming a two-tier Clos. Every leaf connects to every spine; no leaf-to-leaf or spine-to-spine data links exist. Use interface-based eBGP unnumbered with IPv6 link-local next hops for IPv4 unicast transport prefixes and ECMP. Assign deterministic private ASNs: both spines 4200000000, leaf1 4200000001, leaf2 4200000002, and border leaf 4200000003. Assign unique /32 loopbacks and router IDs. The border is a leaf role attached to both spines. No iBGP session is needed between spines sharing an ASN.

This models NVIDIA Cumulus Ethernet design principles, not an NVIDIA Spectrum-X validated platform. NVIDIA recommends BGP unnumbered for datacenter deployments and documents a common spine ASN with unique leaf ASNs. References: https://docs.nvidia.com/networking-ethernet-software/cumulus-linux-517/Layer-3/Border-Gateway-Protocol-BGP/Basic-BGP-Configuration/ and https://docs.nvidia.com/networking-ethernet-software/cumulus-linux-517/Layer-3/Border-Gateway-Protocol-BGP/ . Fabric reference: https://docs.nvidia.com/networking-ethernet-software/guides/EVPN-Network-Reference/Data-Center-Networking-Concepts/ . The NVIDIA reference also covers EVPN; this design adopts its routed underlay principles and keeps overlay termination on Kube-OVN workers.

Advertise loopbacks and attached worker prefixes with explicit filters; the border may additionally originate only the approved default. Prevent leaves from re-advertising spine-learned paths toward another spine. Verify that losing leaf1–spine1 cannot make leaf2 a transit detour to spine2. Keep spines as routed transit devices without workload L2 extension. Enable and validate BFD on fabric adjacencies if supported by the pinned Netlab/FRR combination; the existing 30-second acceptance target applies regardless. Verify IPv6 link-local and IPv4-via-IPv6-next-hop support before approving the version matrix. IPv6 workload service remains outside the initial scope. EVPN/VXLAN on the leaves, RoCE/PFC/ECN, adaptive routing and hardware bandwidth guarantees are not modeled by this FRR baseline.

Use Netlab as the desired-state and router-configuration tool, with containerlab as its container provider. FRR avoids commercial image licensing. Pin Netlab, containerlab, FRR and all images after a compatibility check; do not use floating latest tags. Netlab documents containerlab and libvirt providers: https://netlab.tools/providers/ . FRR routing support has upstream validation evidence: https://release.netlab.tools/_html/frr-clab-bgp . These references establish tool feasibility, not lab acceptance.

### Compute attachment

Baseline is one Kubernetes control-plane VM and two worker VMs, with one worker attached to each leaf. Use existing managed VM capacity if compatible; do not install competing libvirt control on a Proxmox host by assumption. Router containers and VM attachment bridges must share an appropriate network namespace/host or have an explicitly designed interconnect. The inventory gate must name that host and verify virtualization support, OVS prerequisites and capacity before this baseline is approved.

Each leaf access segment gets a separate persistent Linux bridge. A bridge joins only that leaf port and the assigned VM data NICs. No bridge joins the two leaves. Containerlab supports external VM attachment via existing Linux bridges: https://containerlab.dev/manual/kinds/bridge/ . Bridge creation, vNIC ownership and cleanup must be explicit; containerlab does not create these bridges itself. If placement requires a topology change, revise this design before approval.

Workers have management and fabric NICs. Select the fabric NIC/address explicitly using the selected Kube-OVN release's documented tunnel interface option, then verify the effective OVN encapsulation address. Install routes to all remote fabric endpoint prefixes via the local leaf; keep management routes separate. Disable host forwarding or enforce rules preventing management/host bridges from bypassing the fabric. Prove this with a complete-partition test. Admin/API access can remain on management; cross-node VXLAN transport cannot.

### Addressing and MTU

Reserve non-overlapping blocks for management, router loopbacks, leaf access subnets, pods, services and tenant subnets. Example only: loopbacks 10.250.1.0/24; leaf access 10.251.1.0/24 and 10.251.2.0/24; pod allocations within 10.244.0.0/16 and services 10.96.0.0/16. None is approved for use until checked against host routes, VPNs, existing clusters and upstream allocations. Publish one authoritative allocation table. Fabric links are unnumbered and use IPv6 link-local addresses; no /31 allocation is required.

Start with a verified 1500-byte transport and a conservative 1400-byte pod MTU. Verify overhead against pinned versions and actual VXLAN options; adjust only after packet-size tests. Jumbo transport is optional later. Test DF/PMTU and relevant ICMP handling, TCP and UDP; ping alone is insufficient.

### Overlay and gateway

Install Kube-OVN as the cluster CNI with its OVN/OVS VXLAN overlay, explicitly selecting `TUNNEL_TYPE=vxlan` using the pinned release installation mechanism. This replaces the earlier Geneve default for the whole isolated cluster; it is not an additional hand-built tunnel inside the guests. Use a new isolated cluster unless inventory proves a safe existing CNI transition. Do not run two primary CNIs on one cluster. Kube-OVN documents its default Geneve overlay and separately describes direct physical-network underlay mode: https://kubeovn.github.io/docs/v1.14.x/en/start/underlay/ . The latter is not required for this design. Protocol reference: https://kubeovn.github.io/docs/v1.15.x/en/reference/tunnel-protocol/ .

Create tenant A and B with separate Kube-OVN VPCs/subnets, explicit gateway and DNS/service policies, and distinct test workloads. Verify the exact supported VPC peering/policy and service integration for the pinned release before writing manifests. The permitted cross-tenant exception must include routes and policy, not an assumption that NetworkPolicy alone connects separate VPCs.

A dedicated border/gateway router connects to both spines and an isolated external test segment. It advertises only the approved egress/default route into the fabric. Pin the initial overlay egress gateway to a documented worker and use supported Kube-OVN SNAT for tenant traffic; configure return routes to node transport prefixes at the border. If the external test segment needs additional host NAT, confine it to the border-facing segment, record the second translation, and never use it as east–west transport. Verify all behavior on the pinned release. No live upstream routing changes are included.

### KubeVirt VM test

Install pinned KubeVirt on the isolated cluster and create exactly two test guest VMs, vm-a and vm-b, in one dedicated Kube-OVN overlay subnet. Pin vm-a to worker1 behind leaf1 and vm-b to worker2 behind leaf2 with explicit node selectors/required affinity. Record VMI and virt-launcher placement before every test so same-node scheduling cannot yield a false pass. These guests are additional to the three Kubernetes node VMs.

Use the documented KubeVirt pod-network bridge binding and Kube-OVN VM-lifecycle IPAM for the initial IPv4 test. Assign fixed guest IP/MAC through Kube-OVN annotations, not an independently conflicting guest MAC. ManagedTap or Multus is a later revision unless pinned compatibility requires a reviewed change. Official integration reference: https://kubeovn.github.io/docs/v1.18.x/en/kubevirt/static-ip/ . Install a pinned guest image with cloud-init and guest-side TCP/UDP probe tools. Keep the pair in the same authorized tenant subnet for the initial connectivity test; separate tenant-isolation probes continue independently.

Expected path: vm-a guest NIC → virt-launcher/worker1 OVS → VXLAN outer packets from worker1 fabric address → leaf1 → spine → leaf2 → worker2 OVS decapsulation → vm-b guest NIC. Test guest ARP/neighbors, bidirectional ICMP, TCP/UDP, supported MTU, address persistence after VM restart, single-spine recovery and complete fabric partition. Capture VXLAN UDP (normally destination port 4789; verify effective OVS configuration), VNI, outer node addresses and the correlated inner guest IP/MAC flow. No in-guest static VXLAN tunnel is required.

Kube-OVN documents VXLAN limits of 4096 datapaths and 4096 ports per datapath and lack of inport-based ACL support: https://kubeovn.github.io/docs/v1.15.x/en/reference/tunnel-protocol/ . The compatibility matrix must prove the required policy and tenant behavior on pinned versions before approval. Do not silently replace VXLAN with Geneve or omit security tests if unsupported; report the conflict and revise the approved architecture. Inventory must verify nested KVM exposure to worker VMs and enough additional guest CPU/RAM. Hardware acceleration is required for the baseline; software emulation needs a separately reviewed resource/performance revision. Live migration, guest HA and throughput guarantees are outside this first test.

### Acceptance and observability

Run continuous same-leaf and cross-leaf probes with timestamps. Capture a uniquely identifiable pod flow on the source leaf uplink, a spine, destination leaf and management interface; correlate outer endpoint addresses and inner flow. Inspect OVS/OVN endpoint state and kernel routes. Test tenant allow/deny behavior, DNS, ClusterIP services, designated egress and denied external ingress.

Stop one uplink and one spine separately: recovery target is 30 seconds. Remove all inter-leaf paths: workload traffic must fail while administration remains usable; restoring paths must recover it without changing the CNI. Record packet loss and recovery time. A leaf outage may disconnect its single-homed workers; leaf redundancy is a later milestone. A single physical host models logical device failures only. Repeat all relevant cross-leaf path, MTU and fault probes from inside the two KubeVirt guests; pod-only results do not satisfy VM acceptance.

Export routing peer state, interface counters, active path probes and Kube-OVN health to existing monitoring where available. Mark absent/stale signals unknown. Store sanitized evidence with exact artifact and code revisions, commands, expected/actual results and timestamps. Suggested target directories are platform/networking/netlab/, platform/kubernetes/kube-ovn/, docs/evidence/datacenter-network/ and matching tests; these are provisional until canonical repository layout is read.

## Risks / Trade-offs

- VM attachment or host bridge bypass → separate access bridges, explicit routes and mandatory full-partition proof.
- Resource pressure or incompatible runtime versions → read-only capacity inventory and a pinned compatibility matrix before approval.
- Management lockout or shared-host changes → isolated lab interfaces, preserved management, resource ownership and operator-controlled rollout.
- MTU, offload or CNI conflicts → isolated cluster, packet-size tests and captures before fault exercises.
- Missing canonical decisions → reconcile exact approved revisions before dispatch; do not overwrite prior decisions.

## Migration Plan

1. Recover canonical access and attach a read-only inventory receipt. Reconcile capability names, versions, placement, paths and address allocations into a reviewable canonical revision.
2. Have the operator approve that exact revision and specification-bound tasks. Hermes implements; native Codex on r640 reviews exact heads. Shared infrastructure rollout remains an operator action.
3. Deploy and accept the fabric before node attachment; accept endpoint routes before CNI installation; accept baseline overlay before tenant and failure tests.
4. For rollback, remove test workloads and the isolated cluster, detach lab-owned VM NICs, then remove router containers and owned bridges/routes. Preserve management and unrelated resources. Never remove an existing shared CNI or bridge as cleanup.
5. Archive only after independent evidence review and operator acceptance.
