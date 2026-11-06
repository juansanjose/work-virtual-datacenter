# Operator ownership: who owns what, and where its state lives

Phase 5A asks for dependency ownership and storage to be recorded, with NICo's persistence and workflow
services kept separate initially. This is that record, and it covers the whole lab rather than NICo alone,
because the question that keeps coming up is not "does NICo have a database" but "who may touch this machine".

## The rule

**One owner per managed thing.** A host, a fabric, a database or a load balancer has exactly one system
responsible for its life, and every other system integrates through that owner's API or not at all. The
failures this prevents are specific: two provisioners power-cycling the same guest, two MetalLBs fighting
over the same address range, two controllers reconciling the same object.

## The adopted cluster and the host

| thing | owner | state lives | notes |
|---|---|---|---|
| VMs 100-102 (the adopted cluster's nodes) | the cluster | Proxmox `lab-ssd` | not a retirement candidate and not a test target |
| Cluster's workloads and its own add-ons (calico, gpu-operator, cert-manager 1.21.3, Slinky) | the cluster | in-cluster | adopted, not installed by this repository |
| `proxmox-nfs` StorageClass and its provisioner | this repository | `/srv/k8s` on the pool | installed for the cluster's benefit, documented in `docs/storage.md` |
| Slurm controller and the `cpu-workers` NodeSet | this repository | cluster PVs on the pool | installed additively; the cluster's existing releases were not reconfigured |
| Fabric A and Fabric B | this repository (`network/netlab`, containerlab) | containerlab, disposable | NICo does not configure switches; netlab owns the fabric |
| Hedgehog API/controller | Helm releases in `hedgehog`; scheduler chooses worker | Kubernetes CRDs; lab Fabric/VPC objects in `default` | own resources only; no agents enrolled; does not own netlab switches |
| Fabric-to-cluster routing | this repository (`vdc-fabric-routes.service`) | host routes | documented in `docs/fabric-cluster-link.md` |

## Profiles that hold data

| system | owner | storage | separate from |
|---|---|---|---|
| NetBox | this repository | Postgres PVC on `proxmox-nfs`; secrets in `/srv/vdc/netbox` | Nautobot, which is a second profile over the same fixture |
| Nautobot | this repository | Postgres PVC on `proxmox-nfs`; secrets in `/srv/vdc/nautobot` | NetBox |
| Peering Manager | this repository | Postgres PVC on `proxmox-nfs`; secrets in `/srv/vdc/peering-manager` | the device inventories |
| Temporal (the change engine's) | this repository | SQLite file `/srv/vdc/temporal.db` | anything NICo would run |
| NATS JetStream | this repository | `/srv/vdc/nats` | everything else |
| KubeVirt guests | this repository (`guest-bm-01.yaml`) | containerDisk; no PVC yet | the adopted cluster's VMs |
| Host lifecycle records | this repository | `/srv/vdc/virtual-baremetal/hosts.json` | the guests themselves |

## NICo, if it is installed

| dependency | owner when NICo runs | storage | rule |
|---|---|---|---|
| cert-manager | **NICo's own**, in its isolated cluster | in that cluster | the adopted cluster already has one; NICo must not be pointed at it |
| PostgreSQL (NICo Core) | NICo | NICo's own persistence | separate from the profile databases above and from the cluster's |
| PostgreSQL (NICo REST) | NICo | NICo's second database | the bootstrap creates a distinct database and user for it |
| Vault | NICo | NICo's namespace | not shared with anything here |
| Temporal (NICo's) | NICo | its own persistence | **the custom lab Temporal is SQLite and is not an assumed replacement**; they are two systems with the same name |
| Keycloak | NICo | NICo's namespace | identity for NICo's REST API |
| MetalLB | NICo, in its isolated cluster | that cluster | never the adopted cluster |
| Machine-a-Tron | NICo, simulation-only site | mock host state, kept separate | simulated BMC overrides never mix with guests that have real disk and boot effects |
| Guest-backed site | NICo (lifecycle owner) | disposable guest disks | the custom lifecycle exercise keeps its own separate pool |

The `LOCAL_DEV_INSTALL_*` flags in `dev/deployment/devspace/bootstrap-prereqs.sh` are what make those
boundaries enforceable: each prerequisite can be set to 0 and pointed at something that already exists,
rather than silently creating a second copy. The default is to install, which is why the default is not what
this lab would use against a shared cluster.

## BRAVE, if it is run

| thing | owner | storage | rule |
|---|---|---|---|
| VirtualBox and Vagrant on the target | BRAVE | that machine only | never on the Proxmox host, never on a node of the adopted cluster |
| The target VM | this repository | a disposable lab VM's disk on the pool | one provisioning owner at a time; BRAVE and NICo never both touch it |
| Generated state and credentials | BRAVE | outside Git | recorded by path in `compute/brave/`, never committed |

## The chain: physical host to Kubernetes node to KubeVirt guest

The plan asks for this explicitly, and it is worth having in one place because every link has a different
owner and a different blast radius:

    servidor  (Proxmox VE 9.2.3, kernel 7.0.12-1-pve)          owner: its operator
      |
      |-- VM 100 k8s-cp1, VM 101 k8s-w1, VM 102 k8s-w2         owner: the cluster (AGENTS.md §6: hands off)
      |     |
      |     |-- Kubernetes nodes v1.36.5 / v1.36.2             owner: the cluster
      |           |
      |           |-- virt-launcher pods                       owner: KubeVirt, installed by this repository
      |                 |
      |                 |-- KubeVirt guest bm-01                owner: this repository (guest-bm-01.yaml)
      |                       on node k8s-w1, pod IP out of the pod CIDR
      |
      |-- VM 130 (Lustre MGS/MDS+OSS), 131, 132 (Lustre clients, one running k3s)
      |                                                         owner: this repository, disposable
      |
      |-- VM 121 (the retired DRA lab, stopped)                 owner: the retirement archive

The hardware chain is the same shape and is what makes a GPU usable from a guest:

    T4 10de:1eb8 @ 0000:3b:00.0   -> VM 101 (k8s-w1)  -> advertised as nvidia.com/gpu: 1  -> used by the
                                                          inference CRD and its controller
    T4 10de:1eb8 @ 0000:d8:00.0   stays on the host (driver 615.71.09): the second one, not in the cluster
    mlx5 15b3:1017 @ 0000:5e:00.0 -> VM 102 (k8s-w2): the only ConnectX-5, so the host has no mlx5 at all
    82599 8086:10fb @ 0000:19:00.1 -> VM 121 (stopped): the retired lab's passthrough NIC

**Why the chain matters rather than the table alone**: a guest's "physical host" is a Kubernetes node, whose
physical host is a Proxmox VM, whose host is `servidor`. So an action on a guest that reaches the kernel
reaches a node of a cluster that is in use, which is exactly why the lab guests are on `lab-ssd` and why
VirtualBox on the Proxmox host is refused.

## Why this document exists

Three of the four gates in this project have been about ownership rather than capability: a fabric nobody
owns, a Temporal that could mean two different systems, and a host that two provisioners could each believe
they control. Writing it down costs a page and prevents the class of incident where the answer to "who
powered that off" is "probably both".