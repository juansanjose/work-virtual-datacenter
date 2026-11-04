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
| 1 | Repository and adopted Kubernetes baseline | repo + `PLAN.md` + pinned `versions.yaml` |
| 1A | Adopt Slinky/Slurm, run a CPU job | `docs/evidence/vdc-slurm-cpu-job.txt`, `srun` on `cpu-workers-0` |
| 1B | Recover the stopped labs, plan retirement | 14 ZFS snapshots `@retire-20261104`, `inventory/retirement.yaml` |
| 2 | Fabric A through netlab, and Fabric A to the cluster | `bin/verify-netlab-sonic-bgp.sh`, `docs/fabric-cluster-link.md`, pod reaches both loopbacks |
| 3 | Inventory and configuration generation | `bin/verify-render.sh` 11/11, `inventory/fabric-a.yaml` drives the artifacts |
| 3 | Inventory as a source of truth (NetBox, Nautobot over one fixture) | `bin/verify-netbox-source.sh` 8/8, `bin/verify-inventory-agreement.sh` 9/9 |
| 4 | Go rollout engine, Temporal, NATS, drift, react, quarantine, lease, reconcile | 70+ Go tests, `bin/verify-lease.sh` 19/19, `bin/verify-deploy.sh` 18/18 |
| 10 (partly) | Fabric B: two spines, two leaves, eBGP | `bin/verify-fabric-b.sh` 35/35 |
| 12, use case 1 | Exoscale network change: NetBox to verified peer | `bin/netbox-routing-policy-drill.sh` 12/12 |
| extra | Peering Manager profile, seeded with the fabric's peering | `docs/evidence/vdc-peering-manager.txt` |
| 11 | Retirement: audited, and the decision to keep the archive recorded with its numbers | `bin/verify-retirement.sh` 61/61, `bin/retire-labs.sh` refuses the unvalidated, `docs/retirement.md` |
| 12, use case 2 (partly) | A real backend on the T4 (vLLM, pinned image, real completions, recovery after the worker dies) and the versioned API contract, validated by the API server | `bin/inference-backend-up.sh` 6/6, `docs/evidence/together-vllm-t4.txt`, `docs/demos/together-inference-capacity.md` |
| extra | Peering Manager as an input: the sessions the fabric must have, checked against both sources and the live devices | `bin/verify-peering-manager-source.sh` 12/12 with a positive control |

## Next, in order (none of these need a decision from the user)

1. **Phase 12, use case 2, the controller.** The backend is real (vLLM on the T4, 6/6) and the API
   contract validates; nothing reconciles it yet. Build the Go controller: validation, conditions with
   observedGeneration, idempotent reconcile, finalizer, and the second adapter behind the same
   contract. Then scale/delete/insufficient-capacity, then the latency measurement.
2. **Phase 5/5A/5B, virtual bare metal.** Redfish against a real KubeVirt guest (`ksushy`), then the
   NVIDIA Infra Controller and BRAVE profiles. Heavy: KubeVirt on the adopted cluster is a real change
   to a cluster that is in use (see the standing rules in `docs/operating-mode.md`).
3. **Phase 7, Lustre.** HPE CSI with static provisioning over a pre-created filesystem. The host has
   no Lustre today; this starts with deciding whether a lab filesystem is worth the disk.

## Gated: needs a decision that is not mine

| Item | Gate |
|---|---|
| Phase 8B (Run:ai ~20 GiB), 9B (NVCF ~64 GiB), 10 (Hedgehog VLAB ~19 GiB), and any multi-GPU placement claim | RAM. VMs 101 and 102 hold 96 GiB of 125 GiB and are a pre-existing, in-use cluster; exporting or shrinking them needs the owner's say-so |
| *not* gated: real inference on the single T4 | it works today. `k8s-w1` advertises `nvidia.com/gpu=1` and vLLM serves real completions there; this row used to be listed as RAM-blocked and that was wrong |
| Changes to VMs 100-102 | `AGENTS.md` §6: do not modify, restart or reinstall unless explicitly asked |
| Edits to `AGENTS.md` / `SOUL.md` | protected instruction files; needs one click |
| Pushing to the public forks `juansanjose/{dranet,kube-ovn}` | PR-only by rule, never a side effect |

## Known weaknesses, recorded rather than hidden

- The change engine, the rendering pipeline and the drift baseline are **Fabric A only**. Fabric B is
  deployed and verified but not managed by the engine.
- EVPN/VXLAN is not attempted anywhere; whether this SONiC VS build encapsulates is unverified.
- Nothing compares the *devices* with NetBox continuously; drift is measured against rendered artifacts.
- Peering Manager's sessions are checked against the inventory and the live fabric, but the
  engine still does not *generate* neighbour configuration from it: the artifact's `neighbor`
  lines come from the inventory, and this check is what catches the two drifting apart.
- The adoption of the existing cluster has been additive (storage, a Slurm CPU pool, NetBox, Nautobot,
  Peering Manager in their own namespaces); no existing release has been reconfigured.