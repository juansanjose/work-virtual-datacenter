# virtual-datacenter

Practice environment for Go network automation and GPU infrastructure work
(Exoscale network-change and Together AI inference-capacity requirements).

`PLAN.md` is the full consolidated plan. This repository is its implementation:
the profiles this host can actually run, plus the evidence that they run.

## Learn and test the projects

Start with [the tutorial index](docs/tutorials/README.md). Each project has inspection commands,
a guided exercise, expected results, troubleshooting and cleanup. The index labels tests that change
devices, consume the GPU or start another runtime.

## What is here now

**Claim audit, 2026-11-06:** the table mixes implemented features and historical
acceptance results. A recorded pass is not a current health guarantee. See
[the audit](docs/claims-audit.md) for live checks, corrected claims and limits.

| Path | What it is | State |
|---|---|---|
| `platform/hedgehog/`, `profiles/underlay-hedgehog.yaml` | Hedgehog v0.144.1 CRDs/controller as native Helm releases on the adopted cluster; VPC admission exercise | **deployed and API-verified; no switch dataplane enrolled** |
| `PLAN.md` | consolidated plan (source of truth for scope) | imported 2026-11-04 |
| `docs/compatibility.md` | component, version, upstream source, dependencies, tested combination and gate: what is tested here, what is pinned but never run, and what is deliberately unresolved | current |
| `docs/plan-status.md` | **the digest**: each phase's real state, what is next, what is gated, and the known weaknesses | read this instead of `PLAN.md` |
| `docs/operating-mode.md` | the standing rules for continuing without being asked: what is done unasked, what stops it, and how the checks stay honest | current |
| `docs/retirement.md` | what happened to the seven stopped labs, why nothing was destroyed, and the audit that backs it | current |
| `docs/operator-ownership.md` | who owns each dependency, host and fabric, and where its state lives | current |
| `docs/inventory.md` | **verified** host/cluster/PCI/budget inventory | measured on servidor |
| `docs/decisions.md` | governing decisions, including the ones the user set | current |
| `inventory/lab.yaml` | machine-readable inventory (hosts, VMIDs, PCI, pools) | current |
| `versions.yaml` | pinned versions, with a `verified` flag per entry | current |
| `network/lab/frr-reference.clab.yml` | Fabric A reference topology (FRR pair) | **deployed and verified** |
| `network/lab/sonic-node.clab.yml` | SONiC node (containerlab `kind: sonic-vs`) | **deployed and verified** |
| `network/lab/sonic-pair.clab.yml` | two SONiC nodes, eBGP over a wire | **deployed and verified end to end** |
| `network/netlab/topology.yml` | the same fabric defined by netlab | **deployed and verified** (two-stage deploy, see below) |
| `bin/sonic-pair-e2e.sh` | configures and asserts wire naming, port state, eBGP, RIB | passing (2 routes, 2 paths) |
| `bin/verify-netlab-sonic-bgp.sh` | assertions for the netlab-owned fabric | passing (2 routes, 2 paths) |
| `network/netlab/fabric-b/topology.yml` + `bin/fabric-b-up.sh` | Fabric B: two spines, two leaves, eBGP on every link, on its own management network | **deployed and configured** |
| `bin/verify-fabric-b.sh` + `docs/fabric-b.md` | the plan's multi-fabric acceptance, and the three mechanisms it needed | **35/35 pass** |
| `bin/verify-fabric-b-spine-loss.sh` | losing a whole spine: only its sessions fall, the datapath survives on the other spine, and the restore is proven by a reset session uptime | **28/28 pass** |
| `bin/verify-fabric-b-evpn.sh` + `docs/fabric-b-overlay.md` | EVPN/VXLAN over VNI 100 with hosts behind it, negative control first: no EVPN, no reachability; then type-3 IMET, type-2 MAC routes both ways, and host-to-host traffic at about 1 ms | **30/30 pass** |
| `docs/evidence/fabric-b-spine-loss-and-evpn.txt` | both runs, captured from the scripts rather than retyped | captured |
| `docs/evidence/fabric-b-acceptance.txt` | sessions, RIB, cross-leaf traffic, a port-down failure recovering in 1s | captured |
| `bin/netlab-wait-ready.sh` | waits for control plane + daemons + port netdevs | required between the two deploy stages |
| `bin/verify-frr-reference.sh` | FRR assertion: session **and** received RIB | passing (2 routes, 2 paths) |
| `bin/verify-sonic-node.sh` | SONiC assertion: DBs, daemons, data ports, mgmt reachability | passing |
| `bin/netbox-to-inventory.sh` | NetBox to `inventory/fabric-a.yaml`: `--check` names every differing leaf, `--write` regenerates, `--out` writes elsewhere | the direction that was missing |
| `bin/verify-inventory-reverse.sh` + `docs/inventory-reverse.md` | the reverse path proven both ways: edit the database, the check must fail; revert it, the check must fail on the file that moved | **20/20 pass** |
| `docs/evidence/` | captured run output for every claim above | captured |
| `cmd/vdc`, `internal/{inventory,devices,workflow}` | Go rollout engine: inventory -> devices -> staged change with verification and rollback | **runs against the live fabric** |
| `changes/` | the changes themselves (what to configure, what to assert, what must hold after a rollback) | two changes, happy path + failure drill |
| `docs/rollout.md` | how the engine works, and its measured limits | current |
| `internal/devices/sonic.go` | SONiC driver: snapshot, apply, restore, sessions, RIB | tested + live |
| `bin/install-go.sh` | pinned, checksum-verified Go toolchain install | done |
| `internal/temporalwf/` | the same engine as a Temporal workflow: activities do all device I/O | **verified, incl. a worker kill mid-rollout** |
| `bin/temporal-dev.sh` | Temporal dev server, file-backed SQLite on the `lab-ssd` pool | running |
| `docs/evidence/fabric-a-temporal.txt` | workflow history, durable dedupe, worker-kill drill | captured |
| `platform/nats/nats.conf` + `platform/systemd/*.service` | standing lab services: NATS JetStream, Temporal, worker | **running under systemd** |
| `bin/install-lab-services.sh` | installs the units from this repo and starts them | done |
| `docs/events.md` | the event/stream contract and the ack/redelivery rules | current |
| `docs/evidence/vdc-services-and-events.txt` | restart, dedupe, persistence and redelivery proofs | captured |
| `internal/events/` | event types, stable dedupe IDs, JetStream publish, durable consumer with the ack rules | tested + live |
| `internal/drift/` | intended state on the Proxmox pool + drift comparison | tested + live |
| `docs/evidence/vdc-events-agent.txt` | drift detected/published/consumed/not-replayed, and a workflow publishing its outcome | captured |
| `internal/temporalwf/react.go` | drift remediation workflow: re-measure, repair, bounded attempts, cooldown, quarantine marker | 5 workflow tests + live |
| `vdc react` / `vdc quarantine list\|clear` | the reaction worker and the operator's return-to-service path | live |
| `docs/runbooks.md` | operator runbooks: fabric lifecycle, services, drift, react, quarantine | current |
| `network/ansible/render.py` + `templates/frr.conf.j2` | validates the address plan, then renders each device's config from the inventory | 11 checks + live |
| `inventory/fabric-a.yaml` | the source of truth: pools, fabric options, per-device addresses, peers | drives rendering |
| `artifacts/` | rendered configuration + manifest (input revision, the inventory's bytes and data hashes, per-file sha256) | tracked, reviewable |
| `bin/verify-render.sh` | determinism, validation, diffs, staleness (on the inventory's data, not its bytes), and that the render matches the fabric | 14/14 pass |
| `docs/rendering.md` | the pipeline, the shared significance rule and the limits | current |
| `docs/evidence/vdc-rendering.txt` | the proof script's output and the change loop, plus the failures found | captured |
| `vdc change-from-artifact` + `internal/render/` | turns an artifact manifest into a change file with verified provenance | live |
| `internal/workflow/provenance.go` | refuses a change that no longer matches the artifact it was generated from | 5 unit tests + live |
| `docs/evidence/vdc-artifact-change.txt` | tamper refusals, a real prefix deployed and verified at the peer, replay refusal, the additive limitation | captured |
| `internal/devices/reconcile.go` | the family and safe-negation rules, and the session that converges a device in both directions | 7 unit tests + live |
| `docs/evidence/vdc-reconcile.txt` | the artifact withdrawing a prefix, a changed value overwritten rather than negated, and the `Unknown command` failure that found the missing context | captured |
| `network/ansible/device_ops.py` | the Python device adapter: SSH transport, snapshots, parsing, comparison, apply/restore | 10 checks + live |
| `network/netlab/operator-ssh.j2` | the netlab step that makes the operator account able to drive FRR over SSH | live |
| `docs/python-adapter.md` | what the adapter owns, what it deliberately does not, and the transport facts | current |
| `docs/evidence/vdc-python-adapter.txt` | the SSH before/after, the cross-implementation agreement, and the Python write path converging a device | captured |
| `internal/deploy/` + `vdc deploy` | the merge-triggered entry point: signed event, policy, reviewed-bytes and baseline checks, stable deployment identity | 14 unit tests + 18 checks |
| `internal/lease/` + `vdc lock` | one writer per device: taken by a rollout, visible to an operator, TTL-recoverable | 7 unit tests + 19 checks |
| `platform/host/nfs-export.sh` + `docs/storage.md` | cluster storage that is Proxmox storage: dataset on `lab-ssd`, NFSv4 export, node prerequisite, default StorageClass | `make verify-storage` passes |
| `platform/k8s/node-prep/nfs-client.yaml`, `platform/k8s/storage/nfs-provisioner-values.yaml` | the two manifests that make it work, in git rather than in a shell history | live |
| `docs/evidence/vdc-cluster-storage.txt` | the mount failure, the node prerequisite, a pod's bytes on the pool, and the Slurm claim it unblocked | captured |
| `docs/evidence/vdc-cluster-node-w1.txt` | a node NotReady for four months: how it was reached, why it was disabled, and what returned when it was enabled | captured |
| `docs/evidence/vdc-lease-and-refusal.txt` | the lease drill, and the device refusal the transport reported as success | captured |
| `docs/deployment.md` | the entry point's policy, identity and order, and what still has to happen outside it | current |
| `docs/evidence/vdc-deploy-entry.txt` | every refusal path, a real deployment, an idempotent replay, and the manifest-tamper hole it found | captured |
| `docs/demos/exoscale-network-change.md` | use case 1's walkthrough, written against these artifacts rather than invented | current |
| `docs/evidence/vdc-reaction-remediation.txt` | drift repaired, remediation quarantined after bounded attempts, duplicate reaction refused | captured |
| `platform/netbox/` + `bin/deploy-netbox.sh` | NetBox in the adopted cluster: the inventory as a queryable source of truth (profile 1 of 2), database on the Proxmox pool | **deployed and verified** |
| `platform/netbox/{seed.py,verify-api.py}` + `docs/netbox.md` | the fixture loaded from `inventory/fabric-a.yaml` and read back over the REST API | 7 API checks pass |
| `docs/evidence/vdc-netbox.txt` | the deploy/seed output, image digests, and the pool directory behind the database | captured |
| `platform/netbox/to_inventory.py` + `bin/netbox-inventory.sh` | the inventory derived **from NetBox** rather than the YAML file, with the snapshot that records the input revision | NetBox drives rendering |
| `bin/verify-netbox-source.sh` | equivalence with the fixture, identical artifact hashes, and a positive control that changes NetBox | 8/8 pass |
| `docs/evidence/vdc-netbox-source.txt` | the drill, the snapshot, and the intended state installed from NetBox | captured |
| `platform/netbox/set-advertise.py` + `bin/netbox-routing-policy-drill.sh` | a routing-policy change authored in NetBox, rendered, applied canary-first, and verified in the peer's BGP table | 12/12 pass |
| `docs/evidence/vdc-netbox-routing-policy.txt` | that chain end to end, including the removal on the way back | captured |
| `platform/nautobot/` + `bin/deploy-nautobot.sh` | the second inventory profile over the same fixture, in its own namespace | **deployed and verified** |
| `platform/nautobot/{seed.py,verify-api.py}` + `docs/nautobot.md` | Nautobot 3.x seeded and read back, with the model differences from NetBox that cost the debug cycles | 5 API checks pass |
| `docs/evidence/vdc-nautobot.txt` | the deploy/seed output, image digests, and the two failed attempts that preceded it | captured |
| `platform/peering-manager/` + `bin/deploy-peering-manager.sh` | Peering Manager, the third profile: routing policy and peer data in its own namespace, configured by a rendered `configuration.py` | **deployed, seeded and verified** |
| `platform/peering-manager/{seed.py,verify-api.py}` | the fabric's two ASNs, two routers and two peering sessions, loaded and read back through the API | 2/2/2, no problems |
| `docs/peering-manager.md`, `docs/evidence/vdc-peering-manager.txt` | how this image is configured (a module, not env vars), the traps, and what does not read it yet | captured |
| `platform/nautobot/to_inventory.py` + `bin/nautobot-inventory.sh` | the same inventory derived from the second profile, normalising the places the two databases differ | 0 differences from the fixture |
| `bin/verify-inventory-agreement.sh` | the two profiles compared, with a positive control that makes them disagree on purpose | 9/9 pass |
| `docs/evidence/vdc-inventory-agreement.txt` | both snapshots, the comparison, and where each profile keeps the same fact | captured |
| `platform/k8s/slurm/nodeset-cpu.yaml` | a CPU worker pool so `srun` can run on the adopted Slurm | 2 nodes idle, a job ran |
| `docs/evidence/vdc-slurm-cpu-job.txt` | the NodeSet's two mistakes, and the CPU job that meets phase 1A's acceptance | captured |
| `bin/connect-fabric-to-cluster.sh` + `platform/systemd/vdc-fabric-routes.service` | the host-as-router path between the fabric and the cluster, installed as a unit | enabled; pod reaches both loopbacks, 0% loss |
| `docs/fabric-cluster-link.md`, `docs/evidence/vdc-fabric-cluster-link.txt` | every bridge and route, and what the link does not do yet | captured |
| `recovered/`, `docs/recovery.md` | config read out of the five stopped lab VMs (no VM started) | done |
| `bin/inspect-stopped-vm-disk.sh` | zfs snapshot + read-only clone inspection helper | done |
| `bin/lustre-guests-up.sh`, `bin/lustre-server-up.sh`, `bin/lustre-clients-up.sh` | Phase 7: three el9 guests on the pool, a combined MGS/MDS+OSS with the MDT and OST on their own devices, two clients | **server + client 131 mounted; client 132 unmounted after CSI teardown** |
| `bin/rdma-inventory.sh`, `bin/rdma-soft-roce.sh` + `network/rdma/README.md` | Phase 8: the RDMA modules verified per kernel (nothing loaded blindly), the physical path measured (zero endpoints), and verbs traffic between two guests over `rdma_rxe` | **11/11 pass**, emulation only |
| `docs/evidence/vdc-rdma.txt` | both runs captured, plus what emulation cannot supply (rxe exposes no port counters) | captured |
| `docs/lustre.md`, `docs/evidence/lustre-cluster.txt` | the platform decision and its consequence, and the two-client proof: both directions, same sha256 on both sides | captured |
| `bin/lustre-csi-lab-up.sh` / `-down.sh`, `platform/k8s/lustre-csi/` | Phase 7 item 3: the HPE Lustre CSI driver evaluated for static PV/PVC access, every image pinned by digest, on a Kubernetes version inside its matrix | **evaluated, works; not on the adopted cluster, with the reasons recorded; the evaluation cluster is torn down and disabled** |
| `docs/lustre-csi.md`, `docs/evidence/lustre-csi.txt` | the run, the mount the driver created, and the pod's bytes read back identically from the other client | captured |

The table is an implementation index, not the whole roadmap; the inference and virtual-bare-metal tracks are also implemented (see `docs/plan-status.md`). The adopted cluster (VMs 100-102) *is* now
touched, deliberately and only through the Kubernetes API: a node prerequisite installed by a
DaemonSet, storage on the Proxmox pool, a CPU Slurm NodeSet, and NetBox in a namespace of its own. No
existing release (GPU Operator, cert-manager, Slinky, Calico) was reconfigured, VM102 was subsequently recovered from a host OOM kill with 24 GiB RAM after the audit refinement, under the owner's explicit recovery request; VM101 was not restarted or resized.

## Design rules this repo follows

1. **Centralized repository, independently runnable profiles.** One tree, but
   every experiment is a profile that can be deployed and torn down on its own.
   Centralizing is not the same as one permanently-running super-cluster.
2. **Ownership is explicit.** The existing cluster (VMs 100-102) and its
   GPU Operator, cert-manager and Slinky/Slurm installs are *adopted*, never
   re-created. Lab capacity is disposable.
3. **Assert the datapath, not the control plane.** A BGP session that is up can
   carry zero routes; a NodeSet can hold a GPU while its queue is empty. Every
   check in `bin/` asserts the observable effect, not the setup step.
4. **No invented identifiers.** No image tag, chart URL or PCI address goes into
   an executable file unverified. `versions.yaml` marks what has been confirmed.

## Quick start

```bash
# Fabric A reference pairing (FRR), the baseline used to isolate topology
# faults before/alongside the SONiC fabric:
clab deploy -t network/lab/frr-reference.clab.yml
bin/verify-frr-reference.sh          # exits 0 only if routes were actually exchanged
clab destroy -t network/lab/frr-reference.clab.yml

# Fabric A SONiC node. Note the post-boot step: SONiC's boot leaves eth0 down,
# so the management address is unreachable until it is raised.
make sonic-up                        # deploy + raise the mgmt link
make verify-sonic                    # exits 0 only if the node is really operational
make sonic-down

# Fabric A as netlab defines it (two SONiC nodes, eBGP). The deploy is two-stage
# because netlab's config script runs before SONiC creates the port netdevices:
make netlab-up                       # up, wait for boot, netlab initial, verify
make netlab-down

# The Go automation: read the fabric from the inventory, then run a change with
# canary verification and rollback (docs/rollout.md).
make test-go                         # unit tests, no devices needed
make vdc-status                      # live sessions/RIB per inventory node
make vdc-rollout                      # advertise a prefix; asserts on the PEER's RIB
make vdc-drill                        # canary failure -> rollback -> baseline re-checked

# Durable orchestration: the same engine as a Temporal workflow. The workflow ID is
# the change ID, so a replayed submit returns the earlier outcome instead of a
# second rollout, and a killed worker resumes instead of losing the change.
bin/temporal-dev.sh                  # dev server, SQLite on lab-ssd (/srv/vdc/temporal.db)
make worker                          # in another shell: owns the device drivers
make vdc-submit                      # submit changes/add-prefix.yaml as a workflow
make temporal-history                # the recorded history
```

`bin/verify-frr-reference.sh` is deliberately not a "is it up" check: it fails if
bgpd is not running, if the data-plane link is gone, if the session is not
Established, or if the received RIB is empty. All four have been observed as
separate failures on this host. The same applies to `bin/verify-sonic-node.sh`:
it asserts the databases, the daemon set, the front-panel ports and reachability
from this host, and it prints the build defect it knows about instead of hiding
it.

## Known blockers

See `docs/inventory.md` for measurement and `docs/decisions.md` for the ruling.
The current recovery budget is about 15 GiB MemAvailable after restoring VM102 with
24 GiB RAM. All three adopted nodes are Ready. ATLAHS is capped at 8 GiB and four
CPUs. Larger profiles still need explicit peak-memory budgeting; see
[VM102 recovery and capacity](docs/vm102-recovery.md).
