# Compatibility: what is tested here, what is pinned, what is unresolved

The plan asks for one document holding component, version, upstream source, dependencies, the tested
combination and the outstanding gate. This is it. The rule it follows is the repo's: a row says **tested
here** only when something in `docs/evidence/` shows it working, and everything else says what it is.

Three states, and the difference matters more than any single version:

- **tested here**: it was run against this host or this cluster and the evidence file is named.
- **pinned, not installed**: the version and its source are recorded, nothing here has executed it.
- **unresolved**: no version is claimed, because inventing one is what the plan was written to stop.

## Components deployed or evaluated here (historical results; see docs/claims-audit.md for current state)

| component | version | source | depends on | state |
|---|---|---|---|---|
| Proxmox VE | 9.2.3, kernel 7.0.12-1-pve | the host itself | nothing | tested here (`docs/inventory.md`) |
| Docker | 29.9.2 | distribution package | nothing | tested here |
| containerlab | 0.82.0 | `get.containerlab.dev` | docker | tested here (four fabrics deployed) |
| netlab | 26.10 + ansible-core 2.22 | a venv at `/root/.venvs/netlab` | python 3.13, `community.docker` | tested here (Fabric A and B) |
| SONiC VS | branch 202511, build 1265953 | SoniC Azure pipeline artifact, no registry | docker, containerlab | tested here (see below) |
| FRR | 10.2.1 (`quay.io/frrouting/frr:10.2.1`, pinned by digest) | quay.io | containerlab | tested here (reference pairing) |
| Kubernetes (adopted) | control plane **v1.36.5**, workers **v1.36.2** | the cluster in VMs 100-102 | calico | tested here |
| cert-manager | v1.21.3 | existing release, adopted | nothing | tested here (untouched) |
| GPU Operator | v26.3.3 | existing release, adopted | T4 driver | tested here |
| Slinky / Slurm | operator 1.2.4, slurm 26.05 | existing release, adopted | nothing | tested here (`cpu-workers`, a real `srun`) |
| Hedgehog native controller/API | v0.144.1, pinned Helm archives and controller image digest | upstream GHCR charts | existing Kubernetes + cert-manager | tested here (initialization, VPC persistence, admission refusal); no switch dataplane |
| KubeVirt | v1.9.1 | upstream release manifests | nested virtualization | tested here (a guest booted) |
| KubeRay | operator in `default` | upstream release | nothing | tested here (Ray Serve backend) |
| vLLM | `vllm/vllm-openai`, pinned by manifest digest | Docker Hub | the T4 | tested here (serving, with measured latency) |
| Temporal | CLI 1.10.0 / server 1.32.2, file-backed SQLite | upstream release | `/srv/vdc` | tested here (durability, restart) |
| NATS | 2.15.2 + CLI 0.5.1, JetStream | upstream releases | `/srv/vdc/nats` | tested here (no-replay proof) |
| NetBox / Nautobot | NetBox v4.7.4, Nautobot 3.2.8, each pinned by digest | upstream images | Postgres, Redis, `proxmox-nfs` | tested here (both readers, agreement 9/9) |
| Peering Manager | v1.11.1 | upstream image | Postgres, Redis | tested here (read as authored session data) |
| nfs-subdir-external-provisioner | chart 4.0.18, app 4.0.2 | `registry.k8s.io` | NFS from the Proxmox host | tested here (the `proxmox-nfs` class) |
| Lustre | 2.17.0, el9.7 | Whamcloud trees | a patched kernel, dedicated disks | tested here (server, two clients, CSI) |
| Lustre CSI driver | `HewlettPackard/lustre-csi-driver` v0.1.13, pinned by digest | GHCR | a Lustre client on the node, K8s v1.29-v1.34 | tested here on k3s v1.34.13 |
| k3s (lab) | v1.34.13+k3s1, checksum verified | upstream release | nothing | tested here (the CSI evaluation cluster) |
| Go | 1.27.3 | go.dev, checksum verified | nothing | tested here (the engine) |

## Exercise boundaries

The table records pinned lab components, with historical tests. Consult [current validation](validation-2026-11-06.md) for the latest execution.

- Hedgehog has controllers and admission, without switch agents or a forwarding dataplane.
- The adopted cluster has one usable inference T4; run vLLM and Ray sequentially.
- Slurm currently has one usable CPU worker and a second worker with a memory-registration mismatch.
- The Lustre CSI evaluation uses a separate k3s version within the recorded driver matrix; it is not installed on the adopted cluster.
- RDMA verbs use software endpoints on guests 131/132. Hardware RDMA, SR-IOV and DRA allocation are not exercised.
- Redfish implements a limited KubeVirt contract. PXE, BIOS and virtual media are explicitly unsupported.
- ATLAHS supports the bounded paired case study here; its larger quick-test AI case exceeds the memory cap.

Source pins are in `versions.yaml`; implementation links and cleanup are in each [technology lab](technologies/README.md).
