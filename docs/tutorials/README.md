# Datacenter project tutorials

Use this lab to practise operating a small datacenter: find its state, change one thing, test the effect,
and restore the starting state. Run one exercise at a time. Commands in these tutorials run on
`servidor`, from `/root/work/virtual-datacenter`, unless a step says it runs on your laptop.

Start with [connect and inspect the lab](00-start.md). It includes the kubeconfig setup that plain
`kubectl` and Helm need. Then work through the project that interests you.

| Tutorial | What you learn | What its exercise changes |
|---|---|---|
| [Lab access and health](00-start.md) | Proxmox, Kubernetes, containers, logs and exit codes | Inspection only |
| [FRR and SONiC network fabrics](01-network-fabrics.md) | BGP peers, received routes, traffic, failure recovery | Basic checks read; advanced drills interrupt fabric links |
| [NetBox](02-netbox.md) | Inventory as input to network configuration | Snapshots write files; routing-policy drill changes DB and devices |
| [Nautobot](03-nautobot.md) | A second inventory profile and source agreement | Snapshots write files; agreement drill edits DB descriptions |
| [Peering Manager](04-peering-manager.md) | Compare authored peer intent with live BGP | Basic comparison writes snapshots; full drill edits peer data |
| [Rendering and the Go rollout engine](05-network-automation.md) | Inventory, artifacts, canary, rollback, reviewed changes | Renders write files; rollout changes Fabric A |
| [Temporal, NATS and drift remediation](06-workflows-and-events.md) | Durable work, events, deduplication and quarantine | Event tail acknowledges messages; remediation changes devices |
| [Kubernetes NFS storage](07-kubernetes-storage.md) | PVCs, host-backed storage and persistence | Creates and removes test pods, claims and files |
| [Slurm and Slinky](08-slurm.md) | Batch scheduling and a CPU job | Runs a short CPU job |
| [GPU inference, vLLM and Ray](09-inference.md) | Declarative capacity, completions, scaling and latency | Uses the single cluster GPU; advanced tests restart services |
| [KubeVirt, Redfish and host lifecycle](10-virtual-baremetal.md) | VM power control and readiness validation | Advanced drills power-cycle only guest bm-01 |
| [Lustre](11-lustre.md) | Metadata/data targets and shared files | Optional mount plus small test files on clients 131/132 |
| [Lustre CSI](12-lustre-csi.md) | Static PV access, unmount and remount | Starts a separate evaluation k3s on guest 132 |
| [RDMA emulation](13-rdma.md) | Kernel providers and verbs between two guests | Creates software RDMA endpoints on 131/132 |
| [Hedgehog](14-hedgehog.md) | Helm operators, CRDs and network intent admission | Main test uses an invalid server dry run; optional VPC is created |
| [ATLAHS](15-atlahs.md) | Trace-driven simulation and interpreting failed runs | Experimental; full quick test exceeded its 8 GiB cap |
| [Recovery and retirement](16-recovery-and-retirement.md) | Capacity, archives and read-only recovery checks | Inspection and retirement dry run only |
| [Projects still planned](17-planned-projects.md) | NICo, BRAVE, DRANET and the remaining GPU tracks | Readiness inspection only; no invented deployment commands |

The installed lab has three different network projects. Fabric A and the current Fabric B are
SONiC/containerlab/netlab experiments. Hedgehog is a separate Helm controller/API deployment;
no switch agents are enrolled in it. It does not control the netlab switches.

```mermaid
flowchart TD
  P[Proxmox on servidor] --> K[VMs 100 to 102: adopted Kubernetes]
  P --> L[VMs 130 to 132: Lustre and RDMA labs]
  P --> F[Docker: FRR and SONiC fabrics]
  K --> A[NetBox, Nautobot, Peering Manager]
  K --> C[Slurm, KubeVirt, GPU workloads]
  K --> H[Hedgehog controller and CRDs]
  A --> R[Inventory and rendered artifacts]
  R --> G[Go rollout engine and Temporal worker]
  G --> F
  G --> N[NATS events and drift remediation]
```

Check `git status --short` before and after an exercise. Inventory readers and renderers can change local
artifacts; inspect those diffs rather than restoring or committing someone else's edits.

A historical evidence file records one run. Use a project's inspection commands to establish its state
now. A healthy pod, a working API and a working traffic path are different tests. Keep the scope of each
result with it.

For a first session, do access and health, Fabric A, the NetBox snapshot, the Hedgehog VPC exercise,
and the Slurm hostname job. Leave GPU, failure and storage lifecycle drills for their own sessions.
