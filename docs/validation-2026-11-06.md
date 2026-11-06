# Validation and cleanup: 2026-11-06

Executed on `r640` against the adopted cluster and the existing lab fabrics. Raw per-exercise logs are in `/srv/vdc/tutorial-results/2026-11-06-cleanup/`. The [technology index](technologies/README.md) is the current learning surface; older evidence files retain their original dates and context.

## Results

| Area | Execution and observed result |
|---|---|
| Go | `GOMAXPROCS=2 GOMEMLIMIT=1GiB go test -p 1 ./...` passed; event-argument regression tests passed |
| Python/script regressions | ATLAHS quick-test wrapper, ATLAHS case verdict, CSI teardown, netlab readiness and retirement archive checks passed |
| Baseline | `make verify-all`: FRR routes/traffic, Fabric A BGP/loopbacks and VM102 reserve passed |
| SONiC sandbox | Separate standalone node created, verified and removed |
| Fabric B | Uplink loss, spine loss and temporary EVPN/VXLAN exercise passed; overlay removed |
| NetBox | Source reader 8/8 after restoring the persisted token into the replacement pod |
| NetBox routing and reverse write | Routing-policy drill 12/12 and reverse inventory 20/20; peer withdrawal and final drift checks passed |
| Nautobot | Normalized inventory agreement 9/9 after the same credential-recovery fix |
| Peering Manager | Source exercise 12/12, including deliberate disagreement and restoration |
| Netmiko | Python adapter mutation and cross-transport agreement passed |
| Rendering and deployment | Render check, expected canary rollback, signed deployment 18/18, lease/refusal exercise passed |
| Temporal | Fresh workflow applied a prefix; replay returned the existing result; explicit withdrawal restored clean drift and BGP |
| JetStream | Corrected named consumer received 49 events, then zero on replay; tutorial consumer removed |
| Fabric-to-cluster | Initial pod probe failed after VM102 reboot removed its route; project route reinstalled, both loopback probes passed |
| NFS | Persistence exercise passed; temporary namespace/pods/claim removed |
| Slurm/Slinky | `srun --immediate=10 ... hostname` returned `cpu-workers-0`; second worker remains invalid due to memory registration |
| vLLM | InferenceCapacity acceptance 22/22, including generated content, scale-down/up, capacity refusal and finalizer cleanup |
| KubeRay | Ray backend acceptance 13/13; request and workloads removed |
| Inference objectives | Latency suite 9/9 |
| Inference failure handling | Failed workload deletion and live schema-upgrade suite 13/13 |
| GPU Operator | Existing pods inspected; real inference exercised the one allocatable T4 |
| cert-manager | Existing pods ready; Hedgehog/Slinky certificates and issuers Ready |
| KubeVirt/Redfish | Power/identity/auth/refusal tests passed; lifecycle health gate, conflict, quarantine and decommission passed |
| Lustre | Two 64 KiB random payloads, one written from each client, produced matching hashes on both clients; temporary mount/files removed |
| Lustre CSI | Separate k3s evaluation passed including shared data and remount; teardown passed and k3s disabled |
| Software RDMA | RC/UD verbs exercise 11/11; endpoints removed afterward |
| Hedgehog | Native API/controller and invalid VLAN refusal passed; no forwarding claim |
| ATLAHS | Bounded paired case study 8/8, 8 GiB cap, four CPUs, OOM false; simulator outputs present |
| Retirement | Seven full archives passed zstd and VMA verification; VM110 restored as stopped VM190 and removed; seven old VMs retired; post-retirement archive/absence audit passed |

## Problems fixed while running the documentation

- NetBox and Nautobot readers depended on a token left in pod `/tmp` by seeding. Pod replacement lost it. Readers now restore the persisted private credential without printing it and refuse a failed copy. The NetBox verifier stops after a failed read instead of comparing an old snapshot.
- The ATLAHS case wrapper wrote `exit: 0` even after failures and accepted unknown OOM state. It now records the failure count and rejects Docker failure or an unverified OOM result. Mocked regressions cover these paths.
- `make vdc-drill` masked its rollout exit code. It now requires the expected verification-failure exit before checking fabric state.
- `vdc events tail --durable ...` treated `tail` as a positional argument and silently ignored subsequent flags. Both documented and legacy forms now work; unexpected positional arguments fail before connecting. The first attempted tutorial advanced the existing `vdc-agent` consumer by 46 events; the remediation consumer was not used. The corrected isolated consumer proved replay behavior.
- Retirement checked snapshots that would disappear with their volumes and did not understand `retired` state. Independent verified archive hashes now gate deletion; successful deletion updates the inventory and subsequent audits check absence.

## Removed and retained

Removed 33 tracked Kubernetes cache files, the duplicate numbered tutorial series, unused NICo/BRAVE profiles and their planned-only version entries, the uninstalled DRANET readiness entry and clean vendor clone, and the speculative roadmap. Each of 27 retained technologies now has `article.md` and `lab.md`. Two integrated interview demos remain and are scoped to implemented behavior.

VMs 110–113 and 120–122 were removed, with root-only full archives retained under `/var/lib/vz/dump/vdc-retirement/`. Old kubeconfigs moved into that archive. VMs 100–102, Lustre guests 130–132, shared operators and unrelated monitoring/router applications were preserved. See [retirement](retirement.md) for restoration and archive limits.

## Boundaries

These results do not establish physical RoCE, SR-IOV or DRA allocation, distributed MPI/torchrun training, physical PXE provisioning, fleet-wide GPU packing, a production Temporal service, or a Hedgehog forwarding fabric. Those planned integrations were removed from the supported surface. The full ATLAHS quick test still exceeds the retained memory cap. Slurm has one verified usable CPU worker.

The reruns cover each retained exercise’s implemented acceptance path. Destructive reinstall/format commands, shared-operator upgrades, arbitrary recovery actions, remote browser port-forward sessions and unimplemented variants were not executed merely because documentation mentions them. They are instructions with explicit preconditions, not current passing-test claims.
