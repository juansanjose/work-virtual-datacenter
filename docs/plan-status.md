# Plan status: what is done, what is next, what is gated

This file replaces re-reading `PLAN.md` on every turn. Take the top item under **Next** that is not
gated, do it end to end, then move its row up. `PLAN.md` stays the scope of record; this is the digest
of where the work actually stands.

Last updated: 2026-11-04. Nothing here is a claim without a `bin/` script and a `docs/evidence/` file
behind it.

## Done and verified

| Phase | What it is | How it is proven |
|---|---|---|
| 0 | Discover host, cluster, PCI, pools, versions | `docs/inventory.md`, `inventory/lab.yaml` |
| 0 | Compatibility: component, version, upstream source, dependencies, tested combination and gate, for everything this repo runs plus the plan's named topics (SONiC availability, netlab coverage, kube-ovn/KubeVirt networking, nested virtualization, Redfish, DRA/runtime/NRI, Lustre kernels, T4 serving) | `docs/compatibility.md`: every tested row names its evidence, and the unmeasured ones say so |
| 1 | Repository and adopted Kubernetes baseline | repo + `PLAN.md` + pinned `versions.yaml` |
| 1A | Adopt Slinky/Slurm, run a CPU job | `docs/evidence/vdc-slurm-cpu-job.txt`, `srun` on `cpu-workers-0` |
| 1B | Recover the stopped labs, plan retirement | 14 ZFS snapshots `@retire-20261104`, `inventory/retirement.yaml` |
| 2 | Fabric A through netlab, and Fabric A to the cluster | `bin/verify-netlab-sonic-bgp.sh`, `docs/fabric-cluster-link.md`, pod reaches both loopbacks |
| 3 | Inventory and configuration generation | `bin/verify-render.sh` 11/11, `inventory/fabric-a.yaml` drives the artifacts |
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
| 10 (partly) | Fabric B: losing a whole spine, and EVPN/VXLAN over VNI 100 with the datapath asserted | `bin/verify-fabric-b-spine-loss.sh` 28/28, `bin/verify-fabric-b-evpn.sh` 22/22, `docs/fabric-b-overlay.md` |
| 12, use case 1 | Exoscale network change: NetBox to verified peer | `bin/netbox-routing-policy-drill.sh` 12/12 |
| extra | Peering Manager profile, seeded with the fabric's peering | `docs/evidence/vdc-peering-manager.txt` |
| 11 | Retirement: audited, and the decision to keep the archive recorded with its numbers | `bin/verify-retirement.sh` 61/61, `bin/retire-labs.sh` refuses the unvalidated, `docs/retirement.md` |
| 12, use case 2 (failure/upgrade) | Deletion during a failed operation leaves nothing behind; a failed teardown keeps its finalizer; a live CRD schema upgrade preserves objects and status | `tests/acceptance/.../failure-and-upgrade.sh` 13/13, one controller unit test |
| 12, use case 2 (latency) | A declared p95 objective, measured under a declared workload, recorded on the object, and enforced by the controller | `tests/acceptance/inference-capacity/latency.sh` 9/9, `docs/evidence/together-latency-objective.txt` |
| 12, use case 2 (two backends) | The same contract served by vLLM and by Ray Serve through KubeRay, with KubeRay installed and pinned | `tests/acceptance/inference-capacity/ray.sh` 13/13, `docs/evidence/together-ray-backend.txt` |
| 12, use case 2 | The declarative contract and its controller: submit, reconcile, serve, scale, refuse, survive a restart, delete | `tests/acceptance/inference-capacity/run.sh` 22/22, `docs/evidence/together-inference-capacity.txt` |
| extra | Peering Manager as an input: the sessions the fabric must have, checked against both sources and the live devices | `bin/verify-peering-manager-source.sh` 12/12 with a positive control |

## Next, in order (none of these need a decision from the user)

1. **A type-2 route in the overlay.** VNI 100 has SVIs and no hosts, so only type-3 IMET has been exercised.
   Attaching a workload on each leaf would exercise MAC/IP advertisement and a workload-to-workload path,
   which is the first thing a real EVPN overlay does.
2. **The manifest's input hash.** `render.py` keys the manifest on the inventory file's bytes, so a
   data-identical regeneration needs a re-render and a commit. Either key it on the parsed data or document
   that a regeneration is a change; today it is documented (`docs/inventory-reverse.md`).

## Gated: needs a decision that is not mine

| Item | Gate |
|---|---|
| Phase 8B (Run:ai ~20 GiB), 9B (NVCF ~64 GiB), 10 (Hedgehog VLAB ~19 GiB), and any multi-GPU placement claim | RAM. VMs 101 and 102 hold 96 GiB of 125 GiB and are a pre-existing, in-use cluster; exporting or shrinking them needs the owner's say-so |
| Phase 5A (NICo) and 5B (BRAVE) | RAM. NICo's dev stack is a kind node plus cert-manager, PostgreSQL, Vault, Temporal, Keycloak, Core, REST, a site agent and Machine-a-Tron; BRAVE needs a lab VM started to host VirtualBox. With 7 GiB of 125 GiB free from VMs 101-102, neither fits without risking the adopted cluster |
| *not* gated: real inference on the single T4 | it works today. `k8s-w1` advertises `nvidia.com/gpu=1` and vLLM serves real completions there; this row used to be listed as RAM-blocked and that was wrong |
| Changes to VMs 100-102 | `AGENTS.md` §6: do not modify, restart or reinstall unless explicitly asked |
| Edits to `AGENTS.md` / `SOUL.md` | protected instruction files; needs one click |
| Pushing to the public forks `juansanjose/{dranet,kube-ovn}` | PR-only by rule, never a side effect |

## Known weaknesses, recorded rather than hidden

- The change engine, the rendering pipeline and the drift baseline are **Fabric A only**. Fabric B is
  deployed and verified but not managed by the engine.
- EVPN/VXLAN **works on this SONiC VS build**: VNI 100 with type-3 IMET routes exchanged and SVI-to-SVI
  traffic at 0.7 ms, after proving the negative (no EVPN, no reachability). It carries no hosts yet, so no
  type-2 MAC/IP route is exercised, there is no anycast gateway or multihoming, and the overlay was not
  tested together with an underlay failure.
- Nothing compares the *devices* with NetBox continuously; drift is measured against rendered artifacts, and
  nothing re-checks `inventory/fabric-a.yaml` against NetBox on a schedule either: the reverse path is a check
  someone runs (`make verify-inventory-reverse`), not a loop.
- The rendered manifest keys on the inventory file's **bytes**, so a regeneration that changes no
  configuration still invalidates it and needs a re-render and a commit (`docs/inventory-reverse.md`).
- Peering Manager's sessions are checked against the inventory and the live fabric, but the
  engine still does not *generate* neighbour configuration from it: the artifact's `neighbor`
  lines come from the inventory, and this check is what catches the two drifting apart.
- The adoption of the existing cluster has been additive (storage, a Slurm CPU pool, NetBox, Nautobot,
  Peering Manager in their own namespaces); no existing release has been reconfigured.