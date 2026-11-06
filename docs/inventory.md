# Verified inventory (Phase 0)

**2026-11-06 recovery update:** VM102 recovered after a host OOM kill, now with
24 GiB RAM after the claim-audit sizing refinement. All three nodes are Ready.
Host MemAvailable is a snapshot; see the final audit evidence for current headroom.
The tables below retain the original Phase 0 measurements; see
[the current recovery record](vm102-recovery.md) and its captured evidence.

All values measured read-only on `servidor` (the Proxmox host itself, which is
also where this agent runs) on 2026-11-04. Nothing here is copied from the plan's
"reported state" column: where the plan and the measurement disagree, the
measurement wins and the disagreement is noted.

## Host

| Fact | Value | Command |
|---|---|---|
| Node | `servidor` | `hostname` |
| Hypervisor | Proxmox VE 9.2.3, kernel 7.0.12-1-pve | `pveversion` |
| CPU | 56 cores, load average 2.7 | `nproc`, `uptime` |
| RAM | 125 GiB total, **115 GiB used, 8.5-10 GiB available** | `free -h` |
| Bridge | `vmbr0` = `nic0` (e4:43:4b:fb:65:e4); `nic1..nic3` down | `ip -br link` |
| Other ifaces | `tailscale0` up, `docker0` down, several docker bridges | `ip -br link` |
| RAM consumers | VM 101 + VM 102 = 96 GiB of the 115 GiB in use | `qm list` |

**This is the binding constraint on the whole plan.** The plan hedged at
"roughly 7-11 GB available"; the measurement is 8.5-10 GiB, and it is consumed by
a cluster that is out of scope to modify. Any profile deployed on this host must
fit in that window, or wait for a capacity decision.

## Storage (Proxmox)

| Storage | Type | Size | Used | Available |
|---|---|---|---|---|
| `lab-ssd` | zfspool | 1.8 TB | 7.8% | **1.66 TB** |
| `local` | dir | 418 GB | 0.2% | 399 GB |
| `local-zfs` | zfspool | 418 GB | ~0% | 399 GB |

Every existing VM disk (including 100-102 and all stopped labs) lives on
`lab-ssd`, e.g. `scsi0: lab-ssd:vm-110-disk-0,discard=on,iothread=1,size=30G,ssd=1`.
Disk is not a constraint; RAM is.

## VMs

| VMID | Name | State | RAM | Cores | Disk | Passthrough |
|---|---|---|---|---|---|---|
| 100 | k8s-cp1 | running | 12 GiB | 4 | 120 G | - |
| 101 | k8s-w1 | running | 48 GiB | 12 | 550 G | `0000:3b:00.0` (T4 #1) |
| 102 | k8s-w2 | running | 48 GiB | 12 | 550 G | `0000:5e:00.0` (ConnectX-5) |
| 110-112 | kovn-cp1/w1/w2 | **stopped** | 8 GiB each | 4 | 30 G | - |
| 113 | kovn-tor | **stopped** | 2 GiB | 2 | 10 G | - |
| 120-122 | kd-cp1/w1/w2 | **stopped** | 8 GiB each | 4 | 30 G | 121: `0000:19:00.1` |
| 122 note | kd-w2 exists | | | | | (plan expected 120-122; confirmed) |

The stopped labs are **stopped**, which is why their kubeconfigs fail:
`kovn-lab.yaml` -> `https://192.168.1.110:6443` and `kd-lab.yaml` ->
`https://192.168.1.120:6443` both return `no route to host`. That is expected
while the VMs are off and is not evidence of a broken cluster.

`virsh` is absent: this host has no libvirt-managed machines, only Proxmox `qm`.
(`/root/kube/existing-cluster.conf` is a kubeconfig, not a libvirt URI.)

## PCI ownership chain (the part the plan could not see)

| Device | ID | Owner today |
|---|---|---|
| Tesla T4 #1 | `10de:1eb8` @ `3b:00.0` | **passed through to VM 101 (k8s-w1)**; bound to `vfio-pci` |
| Tesla T4 #2 | `10de:1eb8` @ `d8:00.0` | **host**, driver 615.71.09, 15360 MiB (`nvidia-smi`) |
| Mellanox ConnectX-5 (mlx5) | `15b3:1017` @ `5e:00.0` | **passed through to VM 102 (k8s-w2)**; bound to `vfio-pci` |
| Intel 82599ES 10 GbE | `8086:10fb` @ `19:00.0` / `19:00.1` | host / passed to VM 121 (kd-w1) |
| Intel I350 1 GbE | `8086:1521` @ `01:00.0` / `01:00.1` | host (the DRA/VFIO lab device) |

Consequences for the plan:

- Phase 9's "locate the T4 and its current owner" is answered: one T4 is on the
  host, the other is **inside k8s-w1, the node that is NotReady**.
- Phase 8's physical RoCE work has no host-side mlx5. The only ConnectX-5 is
  inside VM 102, so hardware verbs tests must run inside that guest (or via a
  deliberate passthrough re-assignment).
- `vfio_pci`, `vfio_iommu_type1`, `iommufd` and `kvm_intel` are all loaded and
  in use, so IOMMU passthrough is already working on this host.

## Existing Kubernetes cluster (adopt, do not modify)

| Fact | Value |
|---|---|
| kubeconfig | `/root/kube/existing-cluster.conf` |
| Version | k8s-cp1 **v1.36.5**, k8s-w1/w2 v1.36.2 |
| Nodes | k8s-cp1 192.168.1.60 Ready, k8s-w1 192.168.1.61 **NotReady**, k8s-w2 192.168.1.62 Ready |
| Runtime | containerd 2.3.1, Ubuntu 24.04.5 (workers 24.04.4) |
| CNI | Calico (`calico-node` DaemonSet 3 desired / 2 ready) |
| StorageClass | **none defined** |
| Pods | kube-system 18, gpu-operator 13, cert-manager 3, slurm 2, slinky 2 (matches the plan's table exactly) |
| Helm | cert-manager v1.21.3; gpu-operator-1782691915 v26.3.3; slurm 1.2.4 (ns `slurm`); slurm-operator 1.2.4 (ns `slinky`) |

Two facts change plan decisions:

1. **Kubernetes 1.36 means `resource.k8s.io/v1` DRA is served here.** DRANET and
   GPU-DRA work does not need a separate new cluster because of the API version
   (the old k3s 1.31 labs are the ones that could not serve it).
2. **`k8s-w1` is NotReady.** Its kubelet stopped posting node status; the node has been NotReady for
   the whole adoption window, so nothing can be scheduled there. (The cluster also had **no
   StorageClass at all** until 2026-11-04, when `proxmox-nfs` was installed as the default; see
   `docs/storage.md`.) Persistence is no longer the open item: PVCs now have somewhere to live, and
   the lab's non-cluster state (Temporal's SQLite file, JetStream's file store) sits on the same
   Proxmox pool at `/srv/vdc`. What is still unexplained is why this node's kubelet is dead.

## Host tooling

| Tool | State |
|---|---|
| docker | 29.9.2 present |
| containerlab | **0.82.0 installed 2026-11-04** for this project |
| kubectl / helm | present |
| `qm` | present (`virsh` absent) |
| netlab | missing (needs a venv: python 3.13.5 is PEP 668 externally-managed, no pipx) |
| ansible | missing |

## Open gates (unresolved, tracked in `versions.yaml`)

1. ~~**SONiC VS image availability.**~~ **Closed 2026-11-04.** There is no registry
   pull to make; the image is a SONiC Azure pipeline build artifact. Downloaded
   and loaded as `docker-sonic-vs:latest` (branch 202511, `asic_type: vs`, commit
   1354e0ce4, built 2026-11-03), deployed with containerlab `kind: sonic-vs`, and
   verified by `bin/verify-sonic-node.sh`. Two caveats carried forward: `show
   version` crashes on this build, and the container runs no sshd (so a Netmiko
   rollout path is still unproven for this device). Next Fabric A step is driving
   the same device from **netlab**, which is installed but not yet used.
2. **RAM budget** (see above). Hedgehog VLAB alone documents ~19 GiB. No new
   guest or lab cluster has been created because of this.
3. **`k8s-w1` NotReady** and the T4 that lives inside it.
4. **Storage, resolved 2026-11-04**: `proxmox-nfs` is the cluster's default StorageClass, backed by
   the Proxmox pool (`lab-ssd/k8s-volumes` → `/srv/k8s`, exported over NFSv4). `make verify-storage`
   proves a pod's bytes land on the pool. The first thing it unblocked was the pre-existing Slurm
   controller, whose `statesave` claim had been Pending for 23 hours. See `docs/storage.md`.
5. **mlx5 only inside VM 102**, so no host-side RDMA endpoint yet.
