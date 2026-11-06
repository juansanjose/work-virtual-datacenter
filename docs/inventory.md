# Current lab inventory

Machine-readable configuration is in [inventory/lab.yaml](../inventory/lab.yaml) and [versions.yaml](../versions.yaml). The [validation record](validation-2026-11-06.md) records checks from this cleanup.

| Layer | Retained resources | Verification |
|---|---|---|
| Proxmox cluster nodes | 100: k8s-cp1, 101: k8s-w1, 102: k8s-w2 | Three Ready Kubernetes nodes; VM102 has 24 GiB |
| Storage guests | 130: Lustre server, 131/132: clients | Shared-file and CSI exercises; client 132 evaluation k3s normally stopped |
| Network | FRR pair; netlab SONiC fabrics A/B | Routes, traffic, failure recovery and temporary EVPN overlay |
| Kubernetes storage | proxmox-nfs | Pod replacement preserves bytes on host export |
| Operators | GPU Operator, cert-manager, Slinky, KubeRay, KubeVirt, Hedgehog API | See technology-specific limits and tests |
| Applications | NetBox, Nautobot, Peering Manager, Slurm | Independent API/data or CPU-job exercises |
| Host services | vdc-worker, Temporal, NATS, inference controller, Redfish | systemd and end-to-end acceptance |
| GPU | T4 passed to VM101; separate host T4 | Single cluster GPU used sequentially |
| RDMA | Software endpoints in guests 131/132 during exercise | RC/UD verbs; no hardware path claim |

The old VMs 110–113 and 120–122 are retirement assets, tracked in [retirement](retirement.md). Historical baseline pod counts are not desired replica counts. Host free memory changes with running exercises; measure it before allocating workloads.
