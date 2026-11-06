# Operator ownership: who owns what, and where its state lives

Ownership for the retained lab components.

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
| Fabric A and Fabric B | this repository (`network/netlab`, containerlab) | containerlab, disposable | netlab owns both forwarding fabrics |
| Hedgehog API/controller | Helm releases in `hedgehog`; scheduler chooses worker | Kubernetes CRDs; lab Fabric/VPC objects in `default` | own resources only; no agents enrolled; does not own netlab switches |
| Fabric-to-cluster routing | this repository (`vdc-fabric-routes.service`) | host routes | documented in `docs/fabric-cluster-link.md` |

## Profiles that hold data

| system | owner | storage | separate from |
|---|---|---|---|
| NetBox | this repository | Postgres PVC on `proxmox-nfs`; secrets in `/srv/vdc/netbox` | Nautobot, which is a second profile over the same fixture |
| Nautobot | this repository | Postgres PVC on `proxmox-nfs`; secrets in `/srv/vdc/nautobot` | NetBox |
| Peering Manager | this repository | Postgres PVC on `proxmox-nfs`; secrets in `/srv/vdc/peering-manager` | the device inventories |
| Temporal (the change engine's) | this repository | SQLite file `/srv/vdc/temporal.db` | the application databases |
| NATS JetStream | this repository | `/srv/vdc/nats` | everything else |
| KubeVirt guests | this repository (`guest-bm-01.yaml`) | containerDisk; no PVC yet | the adopted cluster's VMs |
| Host lifecycle records | this repository | `/srv/vdc/virtual-baremetal/hosts.json` | the guests themselves |
