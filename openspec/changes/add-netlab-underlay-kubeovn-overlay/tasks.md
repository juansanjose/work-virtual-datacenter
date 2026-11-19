# Tasks

This is a candidate dependency-ordered backlog. No remote implementation or deployment is authorized by this file. Each implementation batch needs a task bound to the approved canonical revision, allowed paths, acceptance evidence and budget. Hermes authors changes; native Codex on r640 independently reviews exact heads. Operator actions own approval and shared rollout.

## 1. Canonical reconciliation and inventory — coordinator, networking, virtualization

- [ ] 1.1 Recover canonical repository access and reconcile this candidate against existing network specs and archived decisions; deliver a revision/capability mapping with conflicts explicitly resolved.
- [ ] 1.2 Capture read-only r640/VM-host inventory: CPU/RAM/storage headroom, virtualization support, cluster/CNI state, bridges, NICs, routes and existing prefixes; verify the receipt identifies a viable router-and-VM attachment host and resource budget.
- [ ] 1.3 Finalize non-overlapping allocations, node/interface/bridge map, image digests, version compatibility and provisional file paths; verify a reviewed matrix against inventory and pinned upstream documentation, including KubeVirt/nested-KVM readiness, VXLAN ACL compatibility, IPv4 over IPv6-link-local eBGP support, VXLAN interface selection, VPC/service behavior, peering and SNAT.
- [ ] 1.4 Publish the reconciled proposal, specs, design, rollback and task batches in the canonical repository; verify strict OpenSpec validation and obtain operator approval of the exact revision before proposing implementation dispatch.

## 2. Routed fabric — networking; 2.1 is offline and can precede live inventory and allocation; 2.2–2.4 depend on 1

- [ ] 2.1 Author an offline topology, validation and runbook under `network/netlab/kubeovn-fabric/` for two spines, two leaves and a designated border, pinned FRR/containerlab versions, NVIDIA-aligned two-tier Clos, unnumbered eBGP, common spine ASN/unique leaf ASNs, no-leaf-transit filters and ECMP; verify topology generation and intended neighbors/routes in isolated validation.
- [ ] 2.2 Add owned-resource lifecycle and read-only verification scripts plus the fabric runbook; verify deployment/recreation in an approved isolated target preserves unrelated interfaces, routes and management.
- [ ] 2.3 After operator-controlled rollout, verify every interface-based eBGP adjacency, shared/unique ASNs, absence of leaf transit, both ECMP next hops and node-prefix reachability; record timestamped routing tables and maximum-size transport probes.
- [ ] 2.4 Add and run uplink/spine fault exercises with restore/cleanup instructions; verify probe recovery within 30 seconds for each single fault and keep raw timing evidence.

## 3. Kubernetes node attachment — virtualization and networking; depends on 2

- [ ] 3.1 Provision one isolated control-plane VM and two worker VMs using the approved VM mechanism, with owned management and fabric NICs; verify worker placement on distinct leaf access bridges and capacity against the approved budget.
- [ ] 3.2 Configure per-leaf gateways and remote transport-prefix routes and prevent management/host forwarding bypass; verify bidirectional worker data-address reachability, selected routes and MTU through the spines.
- [ ] 3.3 Deliver attachment diagram, teardown runbook and bypass check; verify removing every fabric path breaks cross-leaf data-address probes while management remains usable, then restores without route edits.

## 4. Kube-OVN overlay — kubernetes; depends on 3

- [ ] 4.1 Bootstrap the isolated cluster with the pinned Kubernetes/runtime/Kube-OVN compatibility set and explicit fabric tunnel interface/address selection; verify node/CNI readiness, effective OVN endpoint addresses and no competing primary CNI.
- [ ] 4.2 Configure and document overlay MTU and transport firewall rules; verify cross-leaf TCP/UDP, largest supported DF packets, PMTU error handling, DNS and ClusterIP Services using timestamped receipts.
- [ ] 4.3 Create two tenant VPCs/subnets and explicit DNS/service policies; verify within-tenant services work, default cross-tenant probes fail and one explicit routed/policy exception succeeds without opening unrelated flows.
- [ ] 4.4 Implement the designated Kube-OVN egress/SNAT gateway and isolated external test segment; verify forward/return paths, translations, permitted egress and denied unsolicited ingress with captures; document rollback.

- [ ] 4.5 Install pinned KubeVirt and deploy vm-a/vm-b with bridge binding, fixed Kube-OVN addresses and required placement on distinct workers/leaves; verify nested KVM availability, both VMI placements, guest boot/readiness, address persistence after restart, and document guest lifecycle/cleanup.
- [ ] 4.6 Add guest-side ICMP/TCP/UDP and MTU probes plus VXLAN capture checks; verify guest connectivity and correlate the inner guest flow, VNI and worker outer addresses on leaf/spine links, with no management bypass.

## 5. Monitoring — monitoring with networking/kubernetes; depends on 2 and 4

- [ ] 5.1 Integrate route adjacency, link and active fabric probes into existing monitoring; verify healthy, injected-failure and missing/stale observations have distinct states and document dashboard/runbook locations.
- [ ] 5.2 Add overlay probe and tenant-isolation results with exact revision metadata; verify a fabric partition is visible as both underlay and workload failure and no absent telemetry is reported healthy.

## 6. Independent end-to-end acceptance — native Codex on r640; depends on 4 and 5

- [ ] 6.1 Correlate a distinctive cross-leaf pod flow in source-leaf, spine, destination-leaf and management captures; verify VXLAN outer endpoints are fabric addresses and management carries no matching tunnel traffic.
- [ ] 6.2 Run same-leaf control probes alongside cross-leaf pods and both KubeVirt guest VMs during uplink loss, spine loss, complete inter-leaf partition and restoration; verify 30-second single-fault recovery, mandatory complete-partition failure and recovery without overlay reconfiguration.
- [ ] 6.3 Review KubeVirt guest placement/boot/restart/address persistence and VXLAN capture receipts alongside tenant, DNS/service, MTU, egress, telemetry and recreate/cleanup receipts together against every spec scenario; deliver independent exact-revision findings and explicit pass/fail/unknown results, including the single-physical-host limitation.

## Workflow follow-up

- Operator accepts the evidence and integrates protected changes; this console never merges protected changes or deploys shared infrastructure.
- Archive only after canonical reconciliation, required review and operator acceptance. Preserve all evidence and accumulated decisions.
