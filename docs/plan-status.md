# Plan status: what is done, what is next, what is gated

This file replaces re-reading `PLAN.md` on every turn. Take the top item under **Next** that is not
gated, do it end to end, then move its row up. `PLAN.md` stays the scope of record; this is the digest
of where the work actually stands.

Last updated: 2026-11-06. Nothing here is a claim without a `bin/` script and a `docs/evidence/` file
behind it.

## Current recovery and capacity

VM102 recovered from host OOM with 24 GiB (previously 48; initial recovery used 32); all nodes Ready.
Host MemAvailable is about 15 GiB, and ATLAHS is capped at 8 GiB / 4 CPUs.
Headroom is a snapshot, not an admission budget. The 2026-11-06 claim audit is in
[docs/claims-audit.md](claims-audit.md).
See [the recovery record](vm102-recovery.md) and `bin/verify-vm102.sh`.

## Done and verified

| Phase | What it is | How it is proven |
|---|---|---|
| 10 (partly) | Hedgehog native API/controller installed with Helm on the existing cluster, scheduler placement, VPC persisted and invalid VLAN refused by admission; no switch dataplane | `bin/verify-hedgehog.sh`, `docs/evidence/hedgehog-native.txt`, `docs/hedgehog.md` |
| 0 | Discover host, cluster, PCI, pools, versions | `docs/inventory.md`, `inventory/lab.yaml` |
| 0 | Compatibility: component, version, upstream source, dependencies, tested combination and gate, for everything this repo runs plus the plan's named topics (SONiC availability, netlab coverage, kube-ovn/KubeVirt networking, nested virtualization, Redfish, DRA/runtime/NRI, Lustre kernels, T4 serving) | `docs/compatibility.md`: every tested row names its evidence, and the unmeasured ones say so |
| 1 | Repository and adopted Kubernetes baseline | repo + `PLAN.md` + pinned `versions.yaml` |
| 1A | Adopt Slinky/Slurm, run a CPU job | `docs/evidence/vdc-slurm-cpu-job.txt`, `srun` on `cpu-workers-0` |
| 1B | Recover the stopped labs, plan retirement | 14 ZFS snapshots `@retire-20261104`, `inventory/retirement.yaml` |
| 2 | Fabric A through netlab, and Fabric A to the cluster | `bin/verify-netlab-sonic-bgp.sh`, `docs/fabric-cluster-link.md`, pod reaches both loopbacks |
| 3 | Inventory and configuration generation, with staleness judged on the inventory's data rather than its bytes | `bin/verify-render.sh` 14/14, `inventory/fabric-a.yaml` drives the artifacts |
| 3 | Inventory as a source of truth (NetBox, Nautobot over one fixture) | `bin/verify-netbox-source.sh` 8/8, `bin/verify-inventory-agreement.sh` 9/9 |
| 4 | Go rollout engine, Temporal, NATS, drift, react, quarantine, lease, reconcile | 70+ Go tests, `bin/verify-lease.sh` 19/19, `bin/verify-deploy.sh` 18/18 |
| 7 | Lustre: one MGS/MDS+OSS guest and two clients, TCP, MDT and OST on their own devices. Servers and clients both el9 on Whamcloud's patched kernel | `docs/evidence/lustre-cluster.txt` (both directions, sha256 on both clients), `docs/lustre.md` |
| 3 | The inventory path in reverse: NetBox to `inventory/fabric-a.yaml`, with the check proven to fail in both directions | `bin/verify-inventory-reverse.sh` 20/20, `docs/inventory-reverse.md` |
| 7 | Lustre CSI: the HPE Lustre CSI driver evaluated for static PV/PVC access, on a Kubernetes version inside its matrix; a pod's bytes read back identically from the other client; unmount on delete, and a remount returning the same bytes | `bin/lustre-csi-lab-up.sh`, `docs/evidence/lustre-csi.txt`, `platform/k8s/lustre-csi/` |
| 5A, 5B (surveyed) | NICo and BRAVE pinned, measured and gated; ownership recorded. Neither installed: both need memory this host does not have free | `profiles/infra-controller.yaml`, `profiles/brave.yaml`, `docs/operator-ownership.md` |
| 5 (partly) | The host lifecycle: discovered to decommissioned with persistent state, versioned transitions and health gating | `tests/acceptance/virtual-baremetal/lifecycle.sh` 22/22, 26 lifecycle unit tests |
| 5 (partly) | A Redfish adapter over KubeVirt: verified power actions, stable identity, 501 for what it does not implement | `tests/acceptance/virtual-baremetal/redfish.sh` 18/18, `docs/evidence/virtual-baremetal-redfish.txt` |
| 5 (partly) | KubeVirt v1.9.1 on nested virtualization, one booting guest, and the Redfish evaluation: ksushy is not usable (silent no-op power actions) | `docs/evidence/virtual-baremetal-kubevirt.txt`, `docs/virtual-baremetal.md` |
| 10 (partly) | Fabric B: two spines, two leaves, eBGP | `bin/verify-fabric-b.sh` 35/35 |
| 8 (partly) | RDMA: the module survey per kernel (nothing loaded blindly), the physical path measured, and verbs traffic between two endpoints over soft-RDMA, labelled emulation | `bin/rdma-inventory.sh`, `bin/rdma-soft-roce.sh` 11/11, `network/rdma/README.md`, `docs/evidence/vdc-rdma.txt` |
| 10 (partly) | Fabric B: losing a whole spine, and EVPN/VXLAN over VNI 100 with hosts behind it, type-2 routes in both directions and the datapath asserted | `bin/verify-fabric-b-spine-loss.sh` 28/28, `bin/verify-fabric-b-evpn.sh` 30/30, `docs/fabric-b-overlay.md` |
| 12, use case 1 | Exoscale network change: NetBox to verified peer | `bin/netbox-routing-policy-drill.sh` 12/12 |
| extra | Peering Manager profile, seeded with the fabric's peering | `docs/evidence/vdc-peering-manager.txt` |
| 11 | Retirement: audited, and the decision to keep the archive recorded with its numbers | `bin/verify-retirement.sh` 61/61, `bin/retire-labs.sh` refuses the unvalidated, `docs/retirement.md` |
| 12, use case 2 (failure/upgrade) | Deletion during a failed operation leaves nothing behind; a failed teardown keeps its finalizer; a live CRD schema upgrade preserves objects and status | `tests/acceptance/.../failure-and-upgrade.sh` 13/13, one controller unit test |
| 12, use case 2 (latency) | A declared p95 objective, measured under a declared workload, recorded on the object, and enforced by the controller | `tests/acceptance/inference-capacity/latency.sh` 9/9, `docs/evidence/together-latency-objective.txt` |
| 12, use case 2 (two backends) | The same contract served by vLLM and by Ray Serve through KubeRay, with KubeRay installed and pinned | `tests/acceptance/inference-capacity/ray.sh` 13/13, `docs/evidence/together-ray-backend.txt` |
| 12, use case 2 | The declarative contract and its controller: submit, reconcile, serve, scale, refuse, survive a restart, delete | `tests/acceptance/inference-capacity/run.sh` 22/22, `docs/evidence/together-inference-capacity.txt` |
| extra | Peering Manager as an input: the sessions the fabric must have, checked against both sources and the live devices | `bin/verify-peering-manager-source.sh` 12/12 with a positive control |

## Next, in order (none of these need a decision from the user)

Re-read against PLAN.md's phase list, because an earlier version of this section said nothing was left. That
was wrong: phases 6, 8, 8C and parts of 10 are neither done nor gated on capacity. They are:

1. **Phase 6, ATLAHS: pinned, built, backends verified; the rest is the Job packaging and the cases that do not
   fit.** The revision and its 17 submodules are pinned (`fb51a99`), the adapted container build passes
   (upstream's own Dockerfile installs chakra from a moving branch whose current version needs Python >= 3.11,
   against that image's 3.10.12), and `build -r` completes. The documented quick test **cannot complete here**:
   its first AI case needs more than 8.3 GB for LogGOPSim under the 8 GiB bound, and `run.py` asserts and aborts
   before reaching the cases that would fit. So the backends were verified on the repository's own
   `llama_lgs_vs_htsim` case study instead: **8/8**, htsim (7m07s one OS per leaf, 30m24s four OSes) and
   LogGOPSim (8s, 5,769,970 events) both completing inside the bound, cluster untouched. Still to do:
   `simulation/atlahs/` with a Kubernetes Job manifest and recorded provenance (source revision, trace
   provenance, backend, topology, parameters, results), and the 128-GPU, MoE and HPC cases plus the validation
   experiment that compares a simulation against measured hardware. No GPU is needed: it is a simulator.
2. **Phase 8, DRANET's requirements: pinned and measured, not installed.** Pinned at v1.5.0
   (`d0a3f5a6`, Apache-2.0). DRA is served at `resource.k8s.io/v1` on a release where it is stable, and NRI is
   **live** on all three nodes (containerd v2.3.1, `[plugins.'io.containerd.nri.v1.nri']` with `disable=false`,
   and its journal recording `created NRI interface` and `Registered namespace "k8s.io" with NRI`). Its own
   `enable-nri` init container is a no-op here, so no containerd restart would be needed. Both rows that
   `docs/compatibility.md` marked unmeasured are now measured. Not installed: reconfiguring pod networking
   through NRI on a cluster in use is a change to that cluster. What an install would still not prove: its
   `resourceslices` behaviour, per-device resources, and the RDMA path, which has zero physical endpoints.
3. **Phase 8C, distributed launch.** A single-GPU NCCL or PyTorch smoke test on the T4 and a CPU MPI job on
   the Slurm pool, stating plainly what one GPU does not prove (multi-GPU NCCL correctness, cross-node
   collectives).
4. **Phase 6, the fake GPU fleet.** The Run:ai fake GPU operator in a dedicated simulation profile, with the
   scheduling drills (fragmentation, bin-packing, admission failure, simulated node health) and allocation
   events wired to the host lifecycle workflows. The plan warns to verify its coexistence rules before sharing
   a cluster with real GPU components, so the lab k3s (the Lustre CSI evaluation's cluster) is the natural
   place rather than the adopted cluster.

Gated or absent, and *not* in the list above: RDMA over the physical mlx5 (the one PF is inside VM 102 with
`mlx5_core` bound and no `mlx5_ib`, so there are zero physical endpoints, and AGENTS.md §6 keeps hands off
VMs 100-102), Hedgehog's full VLAB (the native controller/API is now deployed; the separate VM-based
mesh still needs its own resource budget), NMX-C/ATLAHS trace capture of real workloads (needs the simulator pinned
first), and the four RAM-budgeted platforms in the gate table below.

## Gated: needs a decision that is not mine

| Item | Gate |
|---|---|
| Phase 8B (Run:ai ~20 GiB), 9B (NVCF ~64 GiB), 10 (Hedgehog VLAB ~19 GiB), and any multi-GPU placement claim | RAM. VMs 101 and 102 now have 72 GiB assigned; the running VM ceilings total 92 GiB of 125 GiB and are a pre-existing, in-use cluster; exporting or shrinking them needs the owner's say-so |
| Phase 5A (NICo) and 5B (BRAVE) | RAM. NICo's dev stack is a kind node plus cert-manager, PostgreSQL, Vault, Temporal, Keycloak, Core, REST, a site agent and Machine-a-Tron; BRAVE needs a lab VM started to host VirtualBox. Current MemAvailable fluctuates around 10–12 GiB; neither stack has a validated peak-memory budget alongside the adopted cluster |
| *not* gated: real inference on the single T4 | it works today. `k8s-w1` advertises `nvidia.com/gpu=1` and vLLM serves real completions there; this row used to be listed as RAM-blocked and that was wrong |
| Changes to VMs 100-102 | `AGENTS.md` §6: do not modify, restart or reinstall unless explicitly asked |
| Edits to `AGENTS.md` / `SOUL.md` | protected instruction files; needs one click |
| Pushing to the public forks `juansanjose/{dranet,kube-ovn}` | PR-only by rule, never a side effect |

## Known weaknesses, recorded rather than hidden

- The change engine, the rendering pipeline and the drift baseline are **Fabric A only**. Fabric B is
  deployed and verified but not managed by the engine.
- EVPN/VXLAN **works on this SONiC VS build**: VNI 100 with type-3 IMET and type-2 MAC routes exchanged,
  hosts behind the VNIs talking across the tunnel at about 1 ms, after proving the negative (no EVPN, no
  reachability). The type-2 advertisement is **MAC-only** on this build, which makes an IP-keyed check report a
  working overlay as broken. The hosts are namespaces rather than workloads, so there is no ARP suppression,
  no anycast gateway and no multihoming, and the overlay was not tested together with an underlay failure.
- Nothing compares the *devices* with NetBox continuously; drift is measured against rendered artifacts, and
  nothing re-checks `inventory/fabric-a.yaml` against NetBox on a schedule either: the reverse path is a check
  someone runs (`make verify-inventory-reverse`), not a loop.
- The rendered manifest records the inventory's bytes and its data, and judges staleness on the data: a
  comment-only change reports that the manifest needs refreshing rather than failing, and a value change is
  stale. What it cannot do is tell a *deliberate* comment change from a typo, so the recorded bytes hash and
  the revision still move on every rewrite of the file.
- Peering Manager's sessions are checked against the inventory and the live fabric, but the
  engine still does not *generate* neighbour configuration from it: the artifact's `neighbor`
  lines come from the inventory, and this check is what catches the two drifting apart.
- The adoption of the existing cluster has been additive (storage, a Slurm CPU pool, NetBox, Nautobot,
  Peering Manager in their own namespaces); no existing release has been reconfigured.