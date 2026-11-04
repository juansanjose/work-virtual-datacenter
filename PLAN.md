# Virtual datacenter implementation plan

## Goal

Build a reproducible virtual datacenter for practicing Go network automation and GPU infrastructure engineering, covering the Exoscale and Together AI requirements in the supplied conversation.

This consolidates the entire exported session, including SONiC, netlab, Kubernetes, KubeVirt, kube-ovn, Hedgehog, inventory and configuration management, Temporal, telemetry, Redfish-controlled virtual bare metal, simulated GPUs, DRANET, RoCE, Lustre, real T4 inference, and the existing Slinky/Slurm deployment. This is a plan only: no cluster changes, project migrations, or deployments have been performed.

Source: `/home/juan/Downloads/find-network-automation-go-exercises-20261103 copy.json`.
Proposed implementation repository: `/home/juan/virtual-datacenter`. Treat remote `/root/work` paths from the export as historical references, not verified local paths.

## Architecture research review

Three research agents reviewed networking/storage, virtual bare metal and AI workloads against upstream documentation on 2026-11-04. The findings and alternatives are recorded at the end of this plan and concrete corrections are incorporated below. All requested profiles and both post-platform interview use cases remain in scope. This is a design review, not live hardware validation.

## Current baseline supplied by the user

As reported on 2026-11-04; verify during discovery rather than treating these as live measurements:

| Infrastructure | Reported state | Consolidation action |
|---|---|---|
| VMs 100–102: `k8s-cp1`, `k8s-w1`, `k8s-w2` | Only running Kubernetes cluster | Adopt as the primary cluster |
| `gpu-operator` | 13 pods | Capture configuration and adopt existing installation |
| `kube-system` | 18 pods | Inventory CNI, DNS, storage and core services; preserve baseline |
| `cert-manager` | 3 pods | Adopt existing installation and certificate configuration |
| `slinky` and `slurm` | 2 pods each; Slinky Slurm on Kubernetes | Bring existing deployment and exercises into this project |
| kube-ovn lab, VMs 110–113 | Stopped; kubeconfig does not respond | Recover reusable configuration, then repurpose or retire |
| KubeVirt/DRA lab, VMs 120–122 | Stopped; kubeconfig does not respond | Recover reusable configuration, then repurpose or retire |

Stopped lab API endpoints are expected to be unreachable; this does not establish a broken cluster. Do not start both old labs simply to make their kubeconfigs respond. Pod counts are a baseline observation, not a health check or a permanent desired replica count.

## Decisions and constraints

- Centralize lab-owned code, deployment configuration, inventory and runbooks in `virtual-datacenter`. Adopt VMs 100–102 as the primary cluster; the stopped labs are migration sources, not assumed running dependencies. The user’s VM ranges supersede the incomplete names in the export. Proxmox VMs and KubeVirt VMs are different layers and must have separate inventories.
- Build two distinct underlays: Fabric A managed through netlab/containerlab and Fabric B managed through Hedgehog. Each owns separate switch instances, links, addressing and routing configuration. Both are required deliverables; concurrent operation depends on the measured resource budget.
- SONiC is the default fabric, following the later user preference. Preserve cEOS as an optional mixed-vendor exercise, subject to image access and licensing.
- Kubernetes manages services and KubeVirt guests. netlab defines topology and uses a supported provider, initially containerlab. Do not invent a netlab Kubernetes operator. A Kubernetes-only switch runtime remains a compatibility milestone, not a prerequisite silently assumed to work.
- Memory figures in the export vary between roughly 7 and 11 GB available. Re-measure available memory on the actual lab hosts. Run profiles sequentially; do not claim the full stack fits that budget.
- Use one inventory system at a time: Nautobot by default, NetBox as the alternative exercise. Keep Peering Manager in scope for routing policy and peer data.
- SQLite is the planned Temporal persistence backend for this development lab, using a single Temporal instance and a persistent database file. Temporal supports SQLite for development and testing only. Redis is only introduced where an application needs it; the export's Redis-backed Temporal design is discarded.
- Treat “redgis” as Redfish, based on context. “Atlas” refers to [ATLAHS (`spcl/atlahs`)](https://github.com/spcl/atlahs), a trace-driven network simulation toolchain for AI, HPC and distributed storage. Treat “NVIDIA orchestration for inference” as a Dynamo evaluation, with a working T4-compatible serving baseline first.
- Keep fake GPU capacity and the real T4 on separately controlled pools. Fake GPUs exercise scheduling, not CUDA computation. T4 does not support MIG; simulated MIG profiles must describe simulated hardware.
- Ethernet connectivity is not proof of RoCE. Separate software RDMA experiments from physical mlx5 tests and from GPU-direct claims.

References: [netlab providers](https://netlab.tools/providers/), [Temporal persistence](https://docs.temporal.io/temporal-service/persistence), [NVIDIA MIG support](https://docs.nvidia.com/datacenter/tesla/mig-user-guide/supported-gpus.html).

## Operator and optional AI profiles

Include SR-IOV Network Operator and NVIDIA Network Operator as hardware-networking modules, and explicitly adopt the existing NVIDIA GPU Operator. Add optional profiles for NVIDIA AI Cluster Runtime (AICR), Dynamo, vLLM, GPU DRA, KAI Scheduler, NVIDIA Run:ai, NVIDIA Cloud Functions (NVCF) and KubeRay. Keep DRANET as the network DRA track. RDMA includes kernel modules, user-space libraries and device allocation, not just a Kubernetes manifest.

| Component | Planned role | Ownership and activation rule |
|---|---|---|
| NVIDIA GPU Operator | Existing GPU drivers, toolkit, device allocation and telemetry | Adopt the installed release; upgrade only after compatibility testing |
| NVIDIA Network Operator | Selected NIC driver and RDMA/networking components | Define exactly which operands it owns before installation |
| SR-IOV Network Operator | PF/VF policy and SR-IOV workload networking | One installation, standalone or integrated with Network Operator; never both |
| GPU DRA | GPU claims and allocation experiments | Version-gated alternative to the adopted allocation path |
| DRANET | Network-device claims and attachment experiments | Separate resources from SR-IOV/device-plugin allocation experiments |
| KAI Scheduler | Optional Kubernetes AI scheduling experiments | Explicit scheduler selection and isolated queues/pools; retain Slinky/Slurm |
| NVIDIA Run:ai | Optional GPU workload management platform | Separate platform profile; verify access, capacity and scheduler ownership |
| BRAVE | Virtual bare-metal provisioning exercise | Dedicated host/profile; compare with KubeVirt and NICo paths |
| NVIDIA Infra Controller (NICo) | Hardware lifecycle and tenant-networking evaluation | Start with mock hosts; isolate lifecycle ownership from custom workflows |
| NVCF | Optional function deployment and invocation platform | Version-pinned control plane and NVCA integration; dedicated resource ownership |
| KubeRay | Ray clusters, batch jobs and Ray Serve | Bounded worker pools and explicit GPU requests; opt-in scheduling integration |
| vLLM | Optional standalone LLM serving backend | Validate pinned release, model and kernels on the T4 |
| Dynamo | Optional inference orchestration with a compatible backend | Begin after standalone inference passes |
| NVIDIA AICR | Optional generation and validation of deployment artifacts | Compare generated configuration with adopted releases before applying |
| RDMA modules and tooling | Host/pod transport support and verification | Hardware/kernel-specific profile, with software emulation clearly separated |

Maintain `docs/operator-ownership.md` with node selectors, hardware IDs, CR owners, driver owner, device allocator and rollback procedure. Resolve shared NFD, Multus, CNI/IPAM, driver and device-plugin components before adding operators. Neither a GPU nor a NIC/VF may be advertised through competing allocation mechanisms.

## Architecture

The existing cluster on VMs 100–102 is the primary management and workload cluster, retaining GPU Operator, cert-manager and Slinky/Slurm. It hosts shared services and, after compatibility checks, KubeVirt guests representing bare-metal servers. Network fabric experiments use their supported runtimes on separately budgeted lab capacity; they are not assumed to run as Kubernetes pods. Inventory feeds deterministic configuration rendering; a Go Temporal service validates and progressively applies changes, while NATS carries health and drift events. Additional profiles introduce Lustre, hardware networking and T4 inference without making the base lab depend on them.

```text
Nautobot OR NetBox + Peering Manager
                |
         Ansible/Jinja2 rendering
                |
     validation -> Go Temporal workflows <--- NATS health events
                       |                         ^
         Fabric A: netlab / SONiC -------------|
         Fabric B: Hedgehog / SONiC -----------|
                  kube-ovn / KubeVirt ---------|
                       |
       Redfish facade -> virtual bare-metal guests
                       |
       workloads: Slinky/Slurm | fake GPU fleet | T4 inference
                       |
          Lustre storage + optional mlx5 RoCE
```

The two underlays have separate switch inventories, management endpoints, ASN allocations and non-overlapping address pools. Shared management services may serve both using an explicit `fabric_id`. Each fabric gets its own Kubernetes/KubeVirt attachment definitions and test endpoints; a workload selects its target fabric. Dual attachment is an additional exercise with explicit route policy, not an implicit bridge between fabrics.

Fabric A uses netlab/containerlab and the custom device rollout workflow. Fabric B uses Hedgehog's supported declarative management interface; custom workflows submit intent through that interface rather than changing Hedgehog-owned switches directly. Keep the fabrics isolated by default. Add a routed interconnect only as a separate exercise with explicit prefix filters and reachability tests. DRANET is a network resource allocation experiment, not a replacement for every CNI function.

## Repository layout

Create these files during implementation, not as empty scaffolding in advance:

```text
README.md                         profile selection and quick start
PLAN.md                           this consolidated plan
versions.yaml                     tested versions, digests and source URLs
Makefile                          documented plan, deploy, verify and teardown targets
inventory/lab.yaml                real hosts, clusters, resources and fabric ownership
profiles/{core,underlay-netlab,underlay-hedgehog,compute,slurm,storage,rdma,inference}.yaml
network/netlab/topology.yml
network/ansible/                   templates and device adapters
platform/{kube-ovn,kubevirt,nautobot,netbox,peering-manager}/
platform/{temporal,nats,observability}/
platform/{gpu-operator,cert-manager}/  adopted release values and versions
platform/{network-operator,sriov-operator,aicr}/
compute/{gpu-dra,kai-scheduler}/
network/rdma/                     module inventory, host setup and transport tests
profiles/{sriov,network-operator,gpu-dra,kai,runai,aicr,vllm,dynamo,nvcf,kuberay}.yaml
profiles/infra-controller.yaml     isolated NICo evaluation
platform/infra-controller/         pinned dependency configuration
compute/infra-controller/          API scenarios and virtual-host integration
profiles/brave.yaml                isolated virtual bare-metal profile
compute/brave/                    pinned inputs, host prerequisites and test scenarios
platform/{nvcf,kuberay}/           pinned platform/operator configuration
compute/ray/                     RayCluster and RayJob examples
compute/distributed/{mpi,pytorch}/ launchers, smoke workloads and checkpoints
profiles/{mpi,torchrun}.yaml       distributed workload profiles
docs/distributed-jobs.md          ranks, rendezvous, transports and failure recovery
inference/{nvcf,ray-serve}/       function definitions and RayService examples
platform/runai/                   deployment configuration and control-plane references
compute/runai/                    projects, policies and example workloads
compute/slurm/                    Slinky/Slurm releases, configuration and test jobs
inventory/retirement.yaml          exact cleanup targets, dependencies and disposition
compute/{redfish,fake-gpu,real-gpu}/
simulation/atlahs/                pinned build, trace inputs and simulation jobs
storage/lustre/
network/{dranet,roce,hedgehog}/
inference/{baseline,vllm,dynamo}/
cmd/vdc/                          Go CLI
internal/{workflow,inventory,devices,health}/
tests/{unit,integration,acceptance}/
docs/{inventory,compatibility,migration,exercises,runbooks}.md
```

Credentials, kubeconfigs, device images, generated secrets and personal application details stay outside version control.

## Phase 0 — Discover resources and resolve compatibility

1. Start with the reported baseline above. Write `docs/inventory.md` and `inventory/lab.yaml` from read-only discovery on VMs 100–102 and the hypervisor: Kubernetes contexts and versions, node capacity, CNI, storage classes, existing VMs, host hypervisor, routes, bridges, free memory and disk, CPU virtualization, GPU placement, mlx5 NICs and IOMMU groups.
2. Distinguish the workstation from remote lab hosts. Use `qm` on Proxmox; use libvirt tools only for actual libvirt-managed machines. Record the ownership chain from physical host to Kubernetes node to KubeVirt guest.
3. Inventory existing networking, kube-ovn, DRA/KubeVirt, Slinky/Slurm, GPU Operator, cert-manager, Hedgehog and ATLAHS repositories in `docs/migration.md`: location, remote, revision, dirty state, reusable assets and secrets to exclude. Do not move repositories during discovery.
4. Write `docs/compatibility.md`: component/version, upstream source, dependencies, tested combination, outstanding gate. Include SONiC image availability and netlab module coverage; kube-ovn/KubeVirt networking; nested virtualization; Redfish backend; Kubernetes DRA/runtime/NRI; Lustre kernel support; T4 serving support.
5. Define each profile's measured resource budget and deployment placement. Start with the smallest topology and one guest. Set an explicit reserve for existing workloads before allowing deployment.

Acceptance: every proposed host/device maps to an observed resource, or is marked unavailable; no guessed image, chart or PCI address remains in an executable deployment file.

## Phase 1 — Repository and Kubernetes baseline

1. Create the repository and copy this plan to `PLAN.md`. Add a README explaining prerequisites and ownership boundaries.
2. Pin dependencies in `versions.yaml` after compatibility checks. Add profile-specific deployment and teardown commands as each component becomes usable.
3. Discover and preserve the active cluster’s CNI and storage baseline; do not assume it uses kube-ovn. Recover kube-ovn configuration from the stopped lab separately. If its exercises require an incompatible CNI, use an isolated, project-managed test cluster or a separately planned migration instead of replacing the primary cluster’s CNI during adoption.
4. Add namespaces, scoped service accounts, quotas and a minimal observability profile. Record baseline health before deployment.
5. Add CI for Go unit tests, Python tests, template rendering and manifest validation against the selected APIs. Integration jobs use a disposable lab or explicit lab context.

Acceptance: the core profile identifies adopted versus newly created resources. Routine profile teardown never uninstalls the adopted GPU Operator, cert-manager, Slinky/Slurm or core cluster services. Resource ownership is visible and documented.

## Phase 1A — Adopt existing projects and Slinky without redeploying them

1. Write `docs/migration.md` as a per-project mapping: old path/repository and revision -> destination -> running resources -> data/secret locations -> adoption method -> verification -> retirement status. Include uncommitted and untracked work before any file moves.
2. Export installed Helm release names, namespaces, chart versions and values, relevant custom resources, RBAC and storage references. Store sanitized desired configuration under `platform/gpu-operator/`, `platform/cert-manager/` and `compute/slurm/`; put sensitive backups outside Git. Record existing release identities so later commands update them rather than installing duplicates.
3. Capture Slurm configuration, partitions, node/GPU assignments, authentication material references, controller state, job data and accounting storage if present. Back up persistent data using a documented restore procedure. Record active jobs before changing anything.
4. Adopt the existing resources in place. Establish a rendered/live diff and explain controller-generated differences before applying changes. Do not transfer resource ownership between Helm releases or controllers implicitly.
5. Add `profiles/slurm.yaml` and `compute/slurm/jobs/` with a CPU smoke job and, after checking GPU ownership, a T4 job. Verify submission, scheduling, completion, output and GPU allocation. Preserve the existing scheduler configuration unless a tested change is needed.
6. Define how Slinky/Slurm and inference share the available T4: start with sequential use and explicit release of the GPU between exercises. Verify the actual Kubernetes/Slurm allocation path; a long-lived slurmd pod may still hold the GPU while the Slurm queue is empty. Test draining and scaling down the relevant GPU NodeSet, with restoration steps, to release the Kubernetes allocation before another profile takes the T4. Do not let both schedulers assume exclusive access to the same device simultaneously.
7. Consolidate lab-owned scripts, manifests and documentation into the destination paths. Keep upstream projects pinned as dependencies rather than copying entire upstream trees. Update local paths, CI, kubeconfig references, automation and entry-point commands. Preserve source revisions and history where needed.

Acceptance: the repository describes the running primary cluster’s adopted applications, existing releases are not duplicated, a Slurm CPU job completes, the available GPU path is documented/tested, and original persistent data and credentials remain recoverable.

## Phase 1B — Recover the stopped labs and plan retirement

1. Inventory VMs 110–113 and 120–122 from the hypervisor, existing repositories, VM configuration and backups first. Identify disks, snapshots, attached devices, bridges, kubeconfigs and any unique data.
2. Assign every old asset one disposition in `inventory/retirement.yaml`: adopt, migrate, repurpose, archive or delete-after-validation. Record exact VM IDs, disk IDs, paths, owners, dependency checks, replacement and backup location. Unclassified assets remain untouched.
3. Recover useful kube-ovn and KubeVirt/DRA experiments into the new project. Start an old lab only if specific state cannot otherwise be recovered and the measured resource budget permits it; bring up the minimum dependencies and return it to its recorded stopped state afterwards.
4. Decide whether isolated test-cluster capacity is needed for CNI, DRA/runtime or nesting compatibility. Repurpose only the required old VMs under the central project; retire the rest after their replacement exercises work. Centralizing the project does not require incompatible experiments to run in the primary cluster.
5. Keep retirement execution until after the relevant migration acceptance tests. Offline VMs alone are not evidence that their disks, snapshots or configurations are disposable.

Acceptance: all seven stopped-lab VMs have an explicit disposition and dependency map; reusable work is preserved; no retired lab remains an undocumented dependency.

## Phase 2 — Fabric A through netlab and Kubernetes connectivity

1. Validate one SONiC node with the chosen image/provider. Distinguish netlab container and VM support: the documented container path uses docker exec and does not start SSH. Prove a remote management endpoint and persistent configuration restoration separately before claiming Netmiko/gNMI rollout support. Add a small FRR reference topology to isolate topology errors without replacing the requested SONiC profile. Add `network/netlab/topology.yml` with one spine, two leaves and two endpoints; expand to two spines after measuring headroom.
2. Allocate non-overlapping management, underlay, overlay and workload ranges in inventory. Configure BGP underlay first, then EVPN/VXLAN if supported by the selected SONiC build and netlab modules.
3. Connect dedicated lab interfaces to existing Kubernetes nodes. Document every bridge and route; do not move management interfaces into container namespaces.
4. Integrate kube-ovn using its documented mechanisms for the pinned version. Add a GoBGP speaker exercise for route advertisement and withdrawal where appropriate.
5. Add two KubeVirt endpoints only after the networking path is proven. Test traffic between guests, pods and fabric endpoints, including MTU and route withdrawal.
6. Add optional cEOS variants once a legitimate image is available. If netlab lacks a required SONiC module, keep the topology and add explicit Ansible configuration rather than pretending the module exists.

Acceptance: expected BGP peers establish; advertised routes match inventory; cross-leaf traffic succeeds; a link failure produces observable recovery; restoring configuration restores reachability.

## Phase 3 — Inventory and configuration generation

1. Deploy Nautobot and its required backing services; seed devices, interfaces, links, addresses, ASNs and roles. Provide a separately selectable NetBox profile using the same fixture data.
2. Add Peering Manager fixtures for external peers and policy; document which system owns each field.
3. Build Ansible/Jinja2 rendering from normalized inventory. Store generated artifacts with an input revision and content hash.
4. Implement Python Netmiko operations for read, snapshot, apply, verify and restore. Prefer supported structured APIs where available; keep CLI behavior platform-specific.
5. Add Batfish pre-change analysis and pyATS or explicit parser-based state checks only for supported platforms. Unsupported checks must report unsupported, never pass silently.
6. Compare normalized intended and running configuration; report meaningful drift without password or timestamp noise.

Acceptance: identical inputs render identically; invalid addressing fails validation; an intentional configuration change appears in a diff and is detected as drift until applied.

## Phase 4 — Go rollout orchestration and remediation

1. Implement a CLI that submits a change identified by inventory revision, rendered artifact hash and target devices.
2. Build the Temporal workflow: validate -> snapshot -> canary -> verify -> staged rollout -> final verification. Use file-backed SQLite persistence on a dedicated persistent volume with a single Temporal instance; configure the pinned development server to persist its database rather than use in-memory storage. Separate Go workflow logic from device activities. Verify that workflow history survives a Temporal pod restart as well as a worker restart.
3. Add bounded retries, timeouts, per-device exclusion, idempotency keys, cancellation and compensating actions. A failed canary stops further rollout; failed verification restores the relevant device snapshot. Redfish power operations are not network configuration rollback.
4. Publish gNMI telemetry where supported and normalized health events into file-backed NATS JetStream streams with durable consumers. Define event IDs, deduplication, retention, explicit acknowledgements and replay behavior. Acknowledge only after durable workflow handoff; make redelivery idempotent and reconcile missed state. Core NATS alone does not provide the promised persistence/replay behavior.
5. Add a remediation worker with cooldowns and attempt limits. Repeated failures quarantine the target and expose the reason instead of triggering an endless loop.
6. Expose workflow state, structured logs, durations, failure counts and drift metrics. Write an on-call runbook and a recovery drill.

Acceptance: kill a worker during rollout and resume without duplicate effects; inject a failed canary and prove no later stage runs; replay an event and prove remediation is not duplicated; restore the last known-good device state.

## Phase 5 — Virtual bare metal through Redfish

1. Deploy KubeVirt after verifying KVM/nested virtualization. Provision one small guest with a dedicated boot disk independent of Lustre.
2. Evaluate a Redfish implementation with a documented KubeVirt backend. Prefer kcli’s documented ksushy Redfish service, which lists KubeVirt support; verify the selected release's API and behavior before choosing it. sushy-tools is another candidate only if the actual virtualization backend is supported.
3. Demonstrate authenticated Redfish inventory, power on/off/reset and boot selection against a real KubeVirt guest. A static DMTF mock is useful for API tests but cannot satisfy this lifecycle requirement.
4. If no maintained backend meets the contract, implement a minimal adapter to KubeVirt's API and clearly document unsupported Redfish actions.
5. Model host lifecycle in Go: discovered -> provisioning -> validating -> ready -> draining -> repairing -> ready, with quarantine and decommission branches. Add persistent state, versioned transitions and health checks.
6. Introduce guest Kubernetes workers only when required by a specific exercise. Map physical hosts, management nodes and simulated bare-metal guests separately.

Acceptance: a Redfish request visibly changes the correct guest; restarting the adapter preserves identity; failed health validation prevents readiness; drain and repair return a healthy guest to service.

References: [kcli](https://kcli.readthedocs.io/en/latest/), [sushy-tools](https://static.opendev.org/docs/sushy-tools/latest/admin/index.html).

## Phase 5A — NVIDIA Infra Controller integration

Integrate [NVIDIA Infra Controller (NICo)](https://github.com/dsx-ai-factory/infra-controller) for host lifecycle and tenant networking. Upstream provides a DevSpace/kind development setup with Machine-a-Tron mock hosts. Its dependencies include PostgreSQL, Vault, Temporal and cert-manager; SQLite remains the choice for our custom Temporal lab, not an assumed replacement for NICo databases. NICo supports a zero-DPU mode; this does not emulate BlueField functionality.

The target is a working NICo deployment managing disposable virtual bare-metal guests through the supported lifecycle path. Mock hosts are an initial validation stage, not the final deliverable. Guest compatibility must be demonstrated; if a specific requirement cannot be implemented, record the missing capability and the next viable deployment option.

1. Pin the repository and submodules in `versions.yaml`. Add `profiles/infra-controller.yaml` and configuration under `platform/infra-controller/`. Start with the documented development profile on an isolated target after measuring resource needs. Machine-a-Tron must use a simulation-only NICo Core site; keep its configuration and state separate from the subsequent guest-backed site. Never mix simulated BMC overrides with guests that have real disk and boot effects. Review bootstrap scripts before running them; avoid duplicating the primary cluster's shared services.
2. Record dependency ownership and storage in `docs/operator-ownership.md`. Keep NICo's persistence and workflow services separate initially. Enable optional hardware-specific components only after their requirements are met.
3. Reproduce mock-host API discovery, allocation and release. Save requests, state transitions and expected results under `compute/infra-controller/`. This is the first acceptance milestone.
4. Evaluate integration with the Phase 5 Redfish facade and KubeVirt guests as lab development work, not guaranteed upstream support. Map BMC inventory, boot/PXE, power operations, host-agent requirements and missing features. Use disposable guest disks; never target VMs 100–102 or retained data with sanitization tests.
5. Assign each managed test host one lifecycle owner. For NICo-owned hosts, the custom Go/Temporal workflow should call the supported NICo API and observe status rather than independently provisioning or resetting the same host. Preserve the custom lifecycle exercise on a separate pool.
6. Map tenant networks to Fabric A or Fabric B with an explicit `fabric_id`. NICo does not configure physical switches; netlab and Hedgehog retain their respective fabric ownership. Validate the documented zero-DPU Flat VPC/HostInband path, including registered NIC MACs, DHCP and allocation requirements, before proposing a link to either fabric. Upstream zero-DPU support alone does not certify the full NICo/ksushy/KubeVirt combination.
7. Compare mock and guest-backed behavior, documenting unsupported attestation, firmware or DPU features. Test cleanup within the isolated profile, including persistent-data disposition and removal of only its owned resources.

Acceptance: mock-host lifecycle scenarios pass first, followed by discovery, provisioning, allocation and release of a disposable guest through NICo. Validate the guest adapter and boot path separately; mock-only success does not complete guest integration. Ownership boundaries and any remaining hardware-specific limitations are documented, and teardown preserves both underlays and the primary cluster.

## Phase 5B — BRAVE virtual bare-metal environment

Add [RafaySystems/BRAVE](https://github.com/RafaySystems/brave) as a distinct virtual bare-metal provisioning track. Upstream uses VirtualBox/Vagrant and supports an existing-host (`infra_exists`) path as well as cloud provisioning. It provides VM-only and EKS Anywhere bare-metal workflows. Its EKSA power management uses VM operations rather than a Redfish BMC; BRAVE is not a ready-made KubeVirt or NICo adapter.

1. Pin the upstream revision in `versions.yaml`. Add `profiles/brave.yaml` and sanitized input templates under `compute/brave/`. Inspect scripts and dependency versions before selecting a compatible host and provisioner.
2. Prefer the existing-host path on dedicated lab capacity after checking nested virtualization, kernel/VirtualBox compatibility, CPU, memory and disk requirements. Do not install a competing hypervisor stack on the primary cluster or Proxmox host without a separately validated placement design. Record any cloud-based alternative as an explicit provisioning choice.
3. Start with the smallest VM-only scenario. Verify repeatable creation, addressing, SSH access, power cycling and teardown. Keep generated state and credentials outside Git and record exact resource ownership for cleanup.
4. Add the EKS Anywhere bare-metal workflow only after the VM baseline passes. Validate PXE reachability, boot-order changes, provisioning success and recovery from an interrupted installation. Pin compatible images and tool versions rather than copying historical example versions.
5. Keep its provisioning/DHCP network isolated from the active cluster and both fabric management networks. If fabric connectivity is needed, implement a documented attachment to Fabric A or B and verify route and address isolation.
6. Compare the resulting lifecycle with the KubeVirt/Redfish and NICo tracks using the same discovery, power, boot, provision and release checklist. If BRAVE guests are later exposed through a Redfish adapter, treat that as additional integration work and test the API contract before connecting NICo.
7. Assign each disposable machine a single provisioning owner. Do not let BRAVE's EKSA workflow and NICo both install or power-cycle the same guest. Integrate only through an explicit handoff with the previous owner inactive.

Acceptance: a reproducible BRAVE VM environment passes power/network/cleanup checks; the selected bare-metal provisioning scenario installs and boots its guests; interruption recovery is recorded; cleanup removes only profile-owned resources. Report upstream behavior separately from any custom KubeVirt/Redfish/NICo integration.

## Phase 6 — Fake GPU fleet and ATLAHS

1. Pin `spcl/atlahs` and its recursive submodules. Reproduce its documented container build and quick test using supplied traces before adding lab integration. ATLAHS converts application traces to GOAL workloads and runs simulation backends such as LogGOPSim and HTSim; verify backend support at the pinned revision.
2. Deploy a pinned [Run:ai fake GPU operator](https://github.com/run-ai/fake-gpu-operator) in a dedicated simulation profile. Verify its coexistence instructions before sharing a cluster with real GPU components.
3. Add scheduling exercises for heterogeneous capacities, fragmentation, bin-packing, admission failure and simulated node health. Introduce fake MIG-capable hardware only as simulation.
4. Connect allocation and health events to the host lifecycle workflows. Compare placement before and after a controlled drain/rebalance operation.

5. Add `simulation/atlahs/` with a container build, Kubernetes Job manifest, trace/input storage and reproducible experiment configuration. Record source revision, trace provenance, backend, topology, parameters and results for every run. This Kubernetes packaging is lab integration work, not an assumed upstream operator.
6. Keep fake GPU scheduling drills and ATLAHS network experiments separate initially. Propose an explicit mapping from lab topology and placement to supported simulator inputs; validate the mapping with a small known case before comparing placement, bandwidth or congestion scenarios. Fake GPU resources do not generate real CUDA/NCCL traces.
7. Start with upstream traces. Later assess tracing real T4 workloads and storage applications against ATLAHS's supported tracing paths. Do not assume a single T4 provides distributed communication traces or that Lustre has a ready-made trace importer. Compare simulator results with measured lab behavior only for equivalent, supported scenarios.

Acceptance: requests consume advertised simulated capacity, unsatisfiable requests remain pending, and rescheduling preserves capacity accounting. The ATLAHS quick test succeeds, a Kubernetes simulation Job preserves its inputs/results, and a repeatable parameter comparison reports simulated application behavior. Results distinguish scheduling simulation, network simulation and measured inference performance.

Reference: [ATLAHS repository and quick test](https://github.com/spcl/atlahs).

## Phase 7 — Lustre managed from Kubernetes

1. Resolve a supported kernel/server/client combination before installation. Start with TCP transport, one combined MGS/MDS and one OSS with a dedicated OST; store manifests and guest configuration in `storage/lustre/`.
2. Prefer KubeVirt guests for kernel-sensitive Lustre servers, with backing disks provisioned independently of Lustre. This keeps lifecycle under Kubernetes without requiring Lustre to bootstrap itself.
3. Provision clients and prove a filesystem mount before introducing CSI. Evaluate the HPE Lustre CSI driver for static PV/PVC access to this pre-created filesystem, checking its pinned Kubernetes compatibility matrix; do not reuse the export's invented Longhorn/Lustre chart.
4. If CSI is unsuitable, document the client mount integration as a lab limitation. Add Kubernetes workload consumption only after the client path is proven.
5. Test shared access, checksums, remount after restart, disk exhaustion and server unavailability. Add an RDMA transport variant only after Phase 8 passes.

Acceptance: two clients read and write consistent data; data survives client restart; errors surface during server failure; backing volumes remain independent of the filesystem they host.

Reference: [Lustre architecture](https://wiki.lustre.org/images/d/da/Understanding_Lustre_Filesystem_Internals.pdf).

## Phase 8 — Network operators, SR-IOV, DRA and RDMA

### Operator and host preparation

1. Record the installed GPU Operator version, allocation mode and operands. Build a compatibility matrix for Kubernetes, runtime/CDI, GPU driver, NIC driver, kernel, firmware, Network Operator and SR-IOV Operator. Do not upgrade the working cluster simply to match the newest documentation.
2. Inspect the physical-to-VM NIC path. VMs 100–102 may expose only virtual NICs; determine whether a physical function or prepared virtual functions can be assigned to the intended worker. Assign PF/VF creation to the layer that actually owns the PF. Do not assume an operator inside a VM can reconfigure the host's physical NIC.
3. Deploy one SR-IOV Operator installation, either managed through the selected Network Operator configuration or independently. Configure one dedicated non-management PF/VF pool first; record original settings and the required drain/reboot behavior.
4. Deploy NVIDIA Network Operator with only the required operands enabled. Select inbox kernel drivers or a supported vendor driver stack explicitly; avoid two installers managing the same modules. Reuse existing shared components where supported.
5. In `network/rdma/`, record required and available modules such as `mlx5_core`, `mlx5_ib`, `ib_core`, `ib_uverbs` and `rdma_cm`; include `rdma_rxe` only for the software-RDMA profile when supported. Verify availability for each host/guest kernel rather than loading every module blindly. Pin compatible rdma-core/libibverbs tools and provider libraries.
6. Verify host RDMA devices, port/link state, GIDs, memory-lock limits and pod access. Select shared-RDMA device-plugin, SR-IOV or DRANET allocation per test pool. Treat RDMA CNI and network-namespace isolation as explicit compatibility choices.
7. Keep GPUDirect RDMA separate: evaluate the supported peer-memory or DMA-BUF path only after GPU, NIC, driver and topology checks. Do not imply that loading `nvidia_peermem` guarantees T4/VM support.

Acceptance: the selected VF reaches its intended workload, RDMA verbs traffic works between two test endpoints, resource release succeeds, and operator reconciliation does not change management networking or existing GPU/Slurm behavior.

References: [SR-IOV Network Operator](https://github.com/k8snetworkplumbingwg/sriov-network-operator), [NVIDIA Network Operator deployment](https://docs.nvidia.com/networking/display/kubernetes2612/deployment-guide-kubernetes.html).

### DRANET and RoCE experiments

1. Pin [DRANET](https://github.com/kubernetes-sigs/dranet) and verify its Kubernetes DRA, runtime and NRI requirements. Begin with an isolated worker and a dedicated interface.
2. Add resource claims and workload examples in `network/dranet/`. Test selection, allocation, release and failure recovery; avoid competing allocation of the same NIC by DRANET and another device manager.
3. Create a software RDMA profile if supported by the host kernel. Label it functional emulation without hardware performance claims.
4. For physical RoCE, inventory mlx5 hardware, firmware, drivers, ports and two reachable RDMA endpoints. Validate host-to-host verbs traffic before attempting Kubernetes allocation or guest passthrough.
5. Define a test-specific QoS/congestion design, MTU and counters. Measure throughput, latency, retransmission/congestion behavior and recovery. Virtual SONiC switches cannot establish physical ASIC lossless-fabric behavior.
6. Test the chosen pod/guest allocation path. Only then attempt Lustre over RDMA. GPU-direct RDMA is a separate hardware compatibility gate.

Acceptance: a claim attaches the intended interface; an unavailable resource fails predictably; teardown releases it; hardware tests report observed hardware counters and performance separately from simulation.

## Phase 8A — Optional GPU DRA and KAI Scheduler

1. Add `compute/gpu-dra/` with pinned API examples, DeviceClass/ResourceClaim definitions and allocation/release tests. Verify Kubernetes feature availability, runtime CDI and driver support before deployment. Preserve the working GPU Operator allocation mode during adoption.
2. Inspect the exact NVIDIA GPU Operator/DRA release model. Current documentation describes a GPUCluster DRA path mutually exclusive with ClusterPolicy; use an isolated test cluster or an explicit tested migration when that restriction applies. Node labels alone do not bypass cluster-scoped incompatibility.
3. Test claims with the selected GPU hardware and separately with supported simulation. Prove allocation, unsatisfied claims, cleanup and restart recovery. Do not assume T4 supports MIG, NVLink ComputeDomains or every DRA sharing feature.
4. Add `compute/kai-scheduler/` and `profiles/kai.yaml`. Pin KAI, opt test workloads into its scheduler, and test queue policy, resource fairness and supported gang scheduling behavior. Keep primary services on their existing scheduling path.
5. Verify KAI's support for the chosen DRA version before combining the two profiles. Run scheduling tests with fake GPUs first, then an exclusive T4 exercise. Slinky continues to own Slurm job scheduling; shared Kubernetes GPU capacity must still have one authoritative allocation path.

Acceptance: the optional profiles can be enabled and removed without displacing existing workloads; GPU claims are released correctly; KAI test queues demonstrate their declared behavior; incompatible combinations are blocked by profile validation.

References: [NVIDIA GPU DRA](https://docs.nvidia.com/datacenter/cloud-native/gpu-operator/latest/dra-intro-install.html), [KAI Scheduler](https://github.com/kai-scheduler/KAI-Scheduler).

## Phase 8B — Optional NVIDIA Run:ai platform

1. Add `profiles/runai.yaml`, `platform/runai/` and `compute/runai/`. Track the full NVIDIA Run:ai platform separately from the existing fake GPU operator and standalone KAI profile; installing either of those does not install the platform.
2. Verify access/entitlement and artifact credentials for the selected release, then choose a supported hosted or self-hosted control plane. Record Kubernetes/GPU Operator compatibility, DNS/TLS, ingress, storage, network access and measured resource requirements before deployment. Keep credentials outside Git.
3. For self-hosting, inventory control-plane database and persistent-storage requirements. The Temporal SQLite decision does not replace databases required by other applications; do not substitute SQLite for an unsupported Run:ai backend. If capacity or dependencies make self-hosting unsuitable, retain the optional profile with an explicit blocker or evaluate hosted control-plane access.
4. Register the target cluster and use version-specific installation configuration. Reuse the adopted GPU Operator where supported. Define Run:ai-managed projects/namespaces explicitly, leaving existing Slinky/Slurm and infrastructure namespaces outside scheduling enforcement.
5. Identify the scheduler components installed by the pinned Run:ai release. Avoid overlapping standalone KAI controllers, webhooks and allocation pools; compare the standalone KAI and Run:ai profiles sequentially or in isolated supported environments unless coexistence is verified.
6. Create two test projects with quotas and workload priorities. Demonstrate submission, quota enforcement, queuing, supported borrowing/preemption and cleanup. Start with whole-GPU allocation on the T4; sharing, DRA and fake-GPU compatibility each require separate validation.
7. Run an inference example using the validated vLLM or Dynamo path where integration is supported. Coordinate exclusive T4 use with Slurm and other profiles, and retain submission records, placement, utilization and latency evidence.
8. Document removal of Run:ai-specific configuration and restoration of scheduler selection without removing the adopted GPU Operator, Slurm data or unrelated resources.

Acceptance: a project workload completes, quota boundaries behave as configured, cleanup releases GPU capacity, and existing Slurm/infrastructure workloads remain unaffected. Missing access or capacity is recorded as an optional-profile blocker rather than represented as a completed deployment.

References: [Run:ai installation](https://run-ai-docs.nvidia.com/self-hosted/getting-started/installation), [scheduler selection](https://run-ai-docs.nvidia.com/self-hosted/platform-management/runai-scheduler/scheduling/default-scheduler).

## Phase 8C — MPI and PyTorch distributed launch

1. Add `profiles/mpi.yaml`, `profiles/torchrun.yaml` and pinned container environments under `compute/distributed/`. Provide MPI rank/hostname and all-reduce checks, plus a PyTorch distributed all-reduce and small checkpointed training example. Start across two CPU workers; add GPU tests only within actual allocated capacity.
2. Support `mpirun` within an existing Slurm allocation, checking the selected Open MPI/Slurm integration and process-management libraries. Add a batch example under `compute/slurm/jobs/`. Validate task count, rank uniqueness, CPU binding and result correctness. Do not nest independent launchers that multiply process counts.
3. Provide a separate Kubernetes MPI launch profile with explicit worker discovery, slots, network connectivity and a documented process-launch mechanism. Evaluate a maintained MPI operator only if needed; do not assume arbitrary pods provide SSH or Slurm integration. Keep runtime libraries compatible between launcher and workers.
4. Support `torchrun` with a unique rendezvous ID per job, a shared reachable endpoint and the `c10d` rendezvous backend. In Kubernetes, define a per-job Service selecting the designated rendezvous host; in Slurm, derive the endpoint from the allocated hosts. Run one torchrun agent per worker host/pod and set processes per node from the allocated CPU/GPU capacity.
5. Document `--nnodes`, `--nproc-per-node`, `--rdzv-id`, `--rdzv-backend`, `--rdzv-endpoint` and `--max-restarts` in `docs/distributed-jobs.md`. The application initializes its process group from launcher-provided environment variables and uses local rank for GPU selection. Test fixed-size launch before elastic membership.
6. Add bounded rendezvous timeouts, unique ports/endpoints for concurrent jobs, DNS/readiness checks and network policy for rendezvous plus worker communication. Endpoint reachability alone is insufficient: prove collective traffic between every worker. Keep job-control endpoints off public ingress.
7. Use Gloo for the initial CPU exercise and NCCL for compatible GPU workloads. Validate MPI/UCX and NCCL transport choices separately over TCP and, after Phase 8 succeeds, RDMA. Capture selected interfaces and transport logs; do not label a run RDMA solely because modules are loaded. Repeat supported tests on Fabric A and Fabric B.
8. Add failure drills: missing participant, duplicate/conflicting job configuration, worker termination, bounded restart and checkpoint recovery. Record that elastic ranks can change and checkpoint identity must not rely on a permanent rank. Test rendezvous-host failure separately from worker failure; do not imply the single rendezvous host is highly available.
9. Launch initial jobs through Slinky/Slurm and the explicit Kubernetes profile. Evaluate KAI/Run:ai admission for worker groups separately. Keep KubeRay launch under Ray's ownership when using Ray training integrations rather than nesting an unmanaged torchrun fleet inside it.
10. Save logs and checkpoints to supported persistent storage, optionally Lustre after its tests pass. A single T4 supports a real single-GPU validation; multi-node CPU execution and fake GPU placement do not prove multi-GPU NCCL correctness or performance.

Acceptance: MPI and torchrun all-reduce checks return known expected values across two CPU workers, rendezvous isolates concurrent jobs, failures terminate or recover within configured bounds, and cleanup releases every worker and allocation. GPU and RDMA results are separately reported only when the required hardware tests pass.

References: [Open MPI with Slurm](https://docs.open-mpi.org/en/main/launching-apps/slurm.html), [torchrun launch and rendezvous](https://docs.pytorch.org/docs/main/elastic/run.html), [checkpoint-aware training](https://docs.pytorch.org/docs/stable/elastic/train_script.html).

## Phase 9 — Real T4 inference and NVIDIA orchestration

1. Locate the T4 and its current owner. Choose one initial path: direct attachment to a Kubernetes worker or passthrough to a worker VM. Avoid unnecessary nested passthrough.
2. Reuse the adopted GPU Operator, driver and toolkit where compatible; validate versions before any upgrade. Coordinate T4 ownership with Slinky/Slurm and verify a real CUDA workload before deploying a model.
3. Establish a T4-compatible inference baseline, explicitly evaluating standalone vLLM in `inference/vllm/` alongside Triton against the pinned releases’ support matrices. Check model architecture, attention kernels, precision, CUDA compatibility and memory use; do not infer compatibility from GPU detection alone. Select a model and precision that fit measured VRAM; record its license and expected output.
4. Add readiness checks, request/load generation, error rate, latency percentiles, GPU memory and utilization. Demonstrate restart recovery and controlled model rollout.
5. Evaluate [NVIDIA Dynamo](https://docs.dynamo.nvidia.com/dynamo) for the requested orchestration layer. The checked Dynamo v1.6.0 installation matrix lists Ampere/Ada/Hopper/Blackwell, not Turing/T4. Keep Dynamo on a supported-hardware path or label a T4 trial explicitly experimental; do not infer runtime support from an API GPU-name enum. Check the exact selected release before deployment. If the chosen backend requires newer hardware, keep the working baseline and document the exact blocked Dynamo capability.
6. Use simulated GPUs for scale/control-plane drills, and the real T4 for numerical inference. A single T4 does not prove multi-GPU distributed serving or disaggregated performance.

Acceptance: the real GPU produces model output, repeated requests pass a correctness check, load tests publish reproducible metrics, and a failed rollout restores a working model version.

## Phase 9A — Optional NVIDIA AICR configuration generation

1. Evaluate [NVIDIA AI Cluster Runtime (AICR)](https://docs.nvidia.com/aicr/overview/introduction/) as a generator and validator of deployment artifacts. Pin a release and check coverage for the actual local environment, T4 and selected components.
2. Store recipe inputs and generation commands in `platform/aicr/`. Generate into a separate output directory, retain provenance and version locks, and diff against the centrally maintained Helm values and manifests.
3. Reconcile release names, namespaces, operator ownership and existing CRs before adopting any generated output. Choose one maintained source per component; do not let AICR output and hand-maintained values drift as independent deployment authorities.
4. Validate generated artifacts offline and against a test profile first. Unsupported local hardware or recipes remain explicit gaps; AICR is optional and must not block the adopted working cluster.

Acceptance: the same pinned inputs produce reproducible artifacts, validation results are retained, and adopting the output creates no duplicate operators or conflicting configuration owners.

Reference for the vLLM evaluation: [vLLM GPU installation requirements](https://docs.vllm.ai/en/latest/getting_started/installation/gpu/).

## Phase 9B — Optional NVIDIA Cloud Functions

1. Add `profiles/nvcf.yaml`, `platform/nvcf/` and `inference/nvcf/`. Pin compatible control-plane, compute-plane and observability components from the selected NVCF release. Verify artifact access, credentials, Kubernetes support, storage, DNS/TLS and gateway requirements.
2. Choose a supported self-managed control plane or an available hosted service. For self-management, measure its resource and database requirements before choosing the primary cluster or an isolated target. Preserve each component's supported persistence requirements; Temporal's SQLite choice is not a global database substitution.
3. Register the GPU cluster and configure NVIDIA Cluster Agent (NVCA), which connects it to NVCF and manages function deployments. Use explicit node/pool boundaries and validate the pinned shared-cluster mode before using VMs 100–102. Reuse the adopted GPU Operator where supported.
4. Inspect the compute stack's scheduling components before installation. Reconcile them with Run:ai, standalone KAI and Slurm ownership; initially run T4-consuming profiles sequentially. No platform may independently assume the same GPU is available.
5. Package a known-working inference container as a versioned function with declared endpoints, health checks and resource limits. Begin with the validated T4 model; evaluate vLLM or Dynamo packaging only against documented function interfaces and backend compatibility.
6. Test registration, deployment readiness, authenticated invocation, expected output, failure reporting and undeployment. Record startup time, latency, request errors and GPU utilization. Add scaling tests only within real capacity; one T4 does not demonstrate multi-replica GPU availability.
7. Test a new function version and restoration of the previous version. Undeploy functions through the supported API/CLI before removing the agent; clean up registration and credentials using the pinned procedure.

Acceptance: an authenticated function invocation returns the expected result, the chosen version is observable, undeployment releases resources, and existing GPU/Slurm workloads remain usable. Unavailable access or capacity is documented as an optional-profile blocker.

References: [NVCF deployment](https://docs.nvidia.com/nvcf/self-managed/installation-overview), [NVCA cluster registration](https://docs.nvidia.com/nvcf/gpu-cluster-setup), [shared-cluster configuration](https://docs.nvidia.com/nvcf/compute-plane/cluster-configuration).

## Phase 9C — KubeRay jobs and serving

1. Pin a compatible KubeRay operator and Ray image in `platform/kuberay/`; add `profiles/kuberay.yaml`. Bound CPU, memory, worker counts and GPU use before installing. Keep Ray dashboard and job-submission endpoints private or behind authenticated access.
2. Add a small CPU-only `RayCluster` and a `RayJob` in `compute/ray/`. Demonstrate distributed task execution, result capture, bounded worker scaling, failure handling and cleanup. Persist required outputs outside temporary cluster storage.
3. Add one GPU worker using the adopted GPU allocation path and verify a real T4 task. Align Ray logical GPU resources with Kubernetes GPU requests; logical fractions do not provide hardware isolation or create extra physical memory.
4. Add a `RayService` in `inference/ray-serve/` for a small Ray Serve endpoint, then evaluate the validated vLLM model through supported Ray Serve integration. Measure output correctness, latency, memory use and restart behavior. Do not assume seamless upgrades on one T4 when replacement replicas require extra capacity.
5. Keep initial scheduling on the working Kubernetes path. Evaluate KAI or Run:ai integration separately, checking the selected releases' support, head/worker pod templates, queue metadata and admission behavior. Avoid two autoscaling or admission mechanisms independently controlling the same desired capacity.
6. Treat Ray Serve, direct vLLM/Dynamo and NVCF as separately selectable serving exercises. Combine them only for an explicit tested integration; sharing a model does not require stacking every serving platform.
7. Test worker failure and job retry behavior; record what happens on head failure. Add supported GCS fault-tolerance dependencies only if that exercise is enabled. Verify that deleting a RayJob/cluster releases GPU allocations and retains intended results.

Acceptance: CPU RayJob output is correct, a real GPU task completes when hardware is available, RayService serves the expected response, worker scaling stays within bounds, and teardown leaves no orphan workers or device allocations.

Reference: [Ray on Kubernetes](https://docs.ray.io/en/latest/cluster/kubernetes/index.html).

## Phase 10 — Fabric B through Hedgehog and project consolidation

1. Use Hedgehog's documented hhfab QEMU/KVM VLAB and verify download access and resource requirements. The reviewed guide allocates 19,456 MB RAM, 22 vCPUs and 240 GB disk for the small mesh, with larger defaults; confirm the selected version and topology. This is incompatible with assuming only 7–11 GB free is sufficient. VLAB is a control-plane exercise, not evidence of physical data-plane performance. Define Fabric B in `network/hedgehog/` and `profiles/underlay-hedgehog.yaml`, with its own switches, links, addressing and routing allocation. Fabric A remains defined in `network/netlab/topology.yml` and `profiles/underlay-netlab.yaml`.
2. Deploy Fabric B and attach dedicated test endpoints plus the intended Kubernetes/KubeVirt interfaces using supported integration paths. Run supported connectivity, route withdrawal and failure-recovery checks on both fabrics, recording each virtual platform’s limitations. Do not use Hedgehog VLAB to substantiate RDMA throughput or hardware data-plane performance. Run both concurrently when capacity permits; otherwise retain both definitions and execute their profiles sequentially. Never reuse a running switch under two managers.
3. Classify existing repositories as reusable modules, reference material or migration candidates. Initially reference pinned revisions or copy lab-owned configuration with provenance.
4. Move project-owned files only after recording clean/dirty state, preserving history where needed and updating paths, CI and documentation. Keep original projects usable until the replacement passes verification.

Acceptance: both underlays have independent reproducible deployments and passing endpoint-connectivity tests. Deploying, changing or tearing down one fabric does not alter the other's switch configuration or attachments. Shared-service requests identify their target fabric; unexpected cross-fabric traffic is blocked. Imported projects remain traceable and no source repository is lost or silently overwritten.

## Phase 11 — Cut over and clean up leftovers

1. Validate each migrated component from the central repository and record its evidence in `docs/migration.md`. Confirm a usable backup/restore path before retiring its old state. Check primary-cluster health, certificates, GPU workloads and Slurm jobs against the baseline.
2. Make the central repository the documented entry point. Update scripts, CI jobs, scheduled services, shell shortcuts and documentation that still refer to old project paths or cluster contexts. Search for stale references and resolve each one.
3. Archive unique legacy source, dirty changes and required configuration with provenance. Remove superseded duplicate working directories only after the central copy and archive have been verified. Keep upstream dependencies and unrelated projects out of the cleanup list.
4. Execute the reviewed exact-target retirement manifest: decommission selected stopped VMs, remove only their identified unneeded disks/snapshots, and remove lab-exclusive bridges, routes, namespaces, releases or storage after checking for remaining consumers. Shared host networking, primary-cluster storage and GPU bindings must remain intact. No broad wildcard cleanup.
5. Back up kubeconfig files, then remove only retired contexts and exclusively referenced cluster/user entries. Keep contexts for retained project-managed test clusters. Unreachable but retained contexts should be labelled stopped rather than deleted as broken.
6. Remove obsolete generated manifests, caches and images only when no active or retained profile needs them and required artifacts can be reproduced. Report disk space reclaimed separately from RAM: deleting already stopped VMs does not free running guest memory.
7. Record each deletion, archive and retained exception in `docs/cleanup-report.md`, with the replacement path and verification result. Re-run primary-cluster, Slurm and GPU smoke checks after cleanup.

Acceptance: one canonical repository contains the maintained lab configuration and runbooks; every old project/VM has a recorded disposition; no stale automation targets retired clusters; all retained profiles resolve their inputs; and the active cluster’s workloads remain healthy. Retirement is part of implementation after validation, not an action performed by this planning edit.

## Phase 12 — Interview use cases after platform readiness

Run these two end-to-end use cases after the virtual datacenter platform is ready. Earlier phases establish the components; this phase assembles them into repeatable demonstrations of software ownership.

### Platform readiness gate

Record readiness in `docs/platform-readiness.md`: adopted cluster health; both underlays verified; required inventory, workflow, telemetry and compute profiles passing; migration/cleanup status; backups and recovery procedures; measured resource headroom. Every remaining optional profile must have a documented enabled, deferred or blocked disposition. A dependency required by a use case must pass before that use case starts. Use disposable lab targets and retain the active cluster's management access throughout failure injection.

### Use case 1 — Exoscale network change from merged PR to verified devices

Deliverables: `use-cases/exoscale-network-change/`, `tests/acceptance/network-change/` and `docs/demos/exoscale-network-change.md`.

1. Define a concrete VLAN or routing-policy change in NetBox, snapshot the input revision, and render it through Ansible/Jinja2 into a reviewable configuration artifact. Use the selectable NetBox profile for this exercise; document which source revision and artifact are approved by the PR.
2. Add a merge-triggered deployment entry point that authenticates the event and deploys the exact reviewed artifact hash. Give the deployment a stable ID; replayed events and retries must not create duplicate rollouts. Reject stale or superseded changes according to a documented policy.
3. Run syntax, inventory and supported Batfish/state checks before applying anything. Compare live state with the expected baseline and reject unexplained drift. Exercise a structured device API where supported alongside the Python Netmiko adapter.
4. Execute the Go/Temporal rollout on Fabric A: snapshot, canary, post-change verification, staged rollout and final checks. Define failure domains and ordering so both members of a redundant pair are never changed together. Preserve netlab as topology owner; use Hedgehog's supported intent API for any later Fabric B variant.
5. Inject a canary failure and prove that later stages do not run. Restore the relevant snapshot, recheck routes and endpoint connectivity, and retain the failure evidence. Add a separate management-connectivity-loss drill using the proven out-of-band/recovery path; do not assume rollback commands can reach an unreachable device.
6. Repeat a valid change to completion. Kill a workflow worker mid-operation, replay the merge event and submit a conflicting change to verify recovery, idempotency and serialization.
7. Produce an English walkthrough linking PR, commit, inventory revision, artifact hash, workflow history, per-device results, metrics and restored or deployed state. Include a short incident report and explain where automatic recovery stops.

Acceptance: a valid merged change reaches its intended devices with no terminal-driven rollout; an invalid change is rejected; a failed canary prevents further changes and restores tested connectivity; duplicate events cause no duplicate effects; every operation is traceable to the reviewed artifact. The management-loss drill either recovers through the documented path or reports an explicit recovery failure without claiming successful rollback.

### Use case 2 — Together AI declarative inference capacity and recovery

Deliverables: `use-cases/together-inference-capacity/`, `api/`, `internal/controller/`, `tests/acceptance/inference-capacity/` and `docs/demos/together-inference-capacity.md`.

1. Define a small versioned declarative API for inference capacity: model, desired capacity, resource requirements, topology constraints and service objective. Implement a Go Kubernetes controller with validation, observable status conditions, generation tracking, idempotent reconciliation and deletion/finalizer handling.
2. Implement two backend adapters behind the same user-facing contract, choosing compatible paths already validated by the platform, such as direct vLLM and KubeRay/Ray Serve. Backend selection must not require consumers to submit backend-specific deployment manifests. Label any simulator-backed adapter explicitly.
3. Submit one capacity request through the CLI/API. Reconcile provisioning, health validation and model readiness using the established lifecycle owner; use NICo APIs for NICo-owned guests. Associate durable workflow IDs and events with the request and expose progress and actionable failure conditions.
4. Demonstrate create, scale and delete, including insufficient capacity, conflicting updates and repeated requests. Persist explicit lifecycle transitions, quarantine and replacement decisions; include a decommission/RMA disposition without pretending the lab performs physical repairs.
5. Run an inference load and inject failure of a disposable worker. Detect the failure, remove unhealthy capacity from service, drain where possible, repair or replace through the lifecycle backend, validate health and restore service. Verify recovery after restarting the controller or workflow worker and replaying health events.
6. Record utilization, available capacity, fragmentation, request errors and latency before and after a placement/rebalancing decision. Define a latency target and workload before measuring. Compare a baseline placement strategy with the improved policy; stop or revert a rebalance that violates the chosen service objective.
7. Exercise API/state upgrades and deletion during a failed operation. Check that finalizers and compensation preserve required data while removing orphaned capacity. Capture operational runbooks, an architecture decision record and an English walkthrough of the consumer experience.

Acceptance: the same declarative contract drives both adapters; reconciliation survives restart without duplicate resources; health events trigger bounded recovery; create/scale/delete have observable terminal outcomes; placement results include measured tradeoffs. A single T4 validates real inference and recovery within its available capacity. Multi-worker GPU failover and fleet-level utilization claims require additional real GPUs; simulated placement results remain separately labelled and do not count as measured multi-GPU recovery.

### Evidence and interview delivery

Store sanitized evidence in `evidence/exoscale/` and `evidence/together/`, including exact revisions, test inputs, commands, logs, metrics and limitations. Each demo must have a repeatable reset procedure, a successful run and an injected-failure run. Prepare an architecture explanation, a reviewed Go/Python change and an incident narrative for each. Keep lab results distinct from claims about prior production experience.

## Exercises and completion evidence

Maintain `docs/exercises.md` with requirement, setup, fault, expected result and evidence path.

| Job requirement | Drill | Evidence |
|---|---|---|
| Production Go and Python | Go workflow plus Python device adapter | Tests, typed interfaces and failure handling |
| Safe network change orchestration | Broken canary and automatic rollback | Workflow history and config diff |
| Source of truth and config generation | Inventory change to reviewed artifact | Input revision and deterministic output |
| Virtual labs and preflight checks | Invalid route or addressing change | Validation rejects the change |
| Drift and visibility | Manual device modification | Drift event and repair result |
| Durable workflows | Worker crash mid-operation | Resumed history without duplicate effects |
| Event-driven systems | Duplicate and delayed health events | Deduplication and bounded remediation |
| BRAVE bare-metal lab | VM lifecycle and PXE provisioning/recovery | Guest state, installation evidence and isolated teardown |
| NICo integration | Mock-host discovery, allocation and release; optional guest adapter | API state transitions and isolated cleanup |
| Host lifecycle and Redfish | Failed provision, repair and decommission | State transitions and guest power state |
| Declarative platform API | Request capacity through CLI/API | Reconciliation and observable conditions |
| GPU utilization and fragmentation | Simulated placement and rebalance | Before/after capacity accounting |
| Application network simulation | ATLAHS trace replay and parameter comparison | Pinned inputs, backend and simulation results |
| Distributed launch | MPI all-reduce and torchrun rendezvous/recovery | Rank counts, numerical results, logs and restored checkpoint |
| Slurm on Kubernetes | Submit CPU and T4 jobs through the adopted Slinky deployment | Job state, output and verified GPU allocation |
| Hardware networking operators | Provision a VF and verify RDMA connectivity | PF/VF ownership, operator status and verbs test |
| GPU DRA | Allocate, fail and release a GPU claim | Claim state and device recovery |
| NVCF serving | Deploy, invoke, update and undeploy a function | Response correctness, version and released capacity |
| KubeRay | CPU/GPU RayJob and RayService exercises | Results, scaling bounds and cleanup |
| Run:ai platform | Submit workloads across two quota-controlled projects | Queue behavior, completion and capacity release |
| KAI scheduling | Queue fairness and supported gang scheduling | Placement and queue events |
| AI configuration generation | Generate and validate an AICR bundle | Pinned recipe, diff and validation report |
| GPU inference | Model rollout on T4 | Correct output and measured latency |
| Storage and interconnect | Lustre failure and RDMA test | Checksums, recovery and transport counters |
| Operational ownership | Incident drill | Runbook, timeline and recovery report |

For each implementation increment: write the behavior check, implement the minimum, run unit/integration tests appropriate to the risk, capture evidence, then commit. Cluster-changing tests must select an explicit lab context and include cleanup.

## Completion gates and remaining decisions

Fabric B can be implemented after the Phase 2 networking baseline and does not depend on completing GPU, Lustre or RDMA work.

The consolidation milestone is Phases 0, 1, 1A and 1B: an adopted primary cluster, centralized existing projects, and a complete retirement map. Phase 11 cleanup follows successful replacement tests for each asset.

After platform readiness, Phase 12 delivers the two interview use cases and their acceptance evidence.

The first network-automation milestone is Phases 0–4: a reproducible network-change workflow with canary verification, rollback, drift and crash recovery. Full completion includes every later profile or an explicit hardware/compatibility blocker with a working alternative; merely listing a component does not complete it.

Before deployment resolve: actual host and cluster access; current memory/disk budget; SONiC images and supported features; KubeVirt nesting; mlx5 inventory and peer connectivity; ATLAHS trace/backend compatibility; T4 ownership; Lustre kernel/client choice; and Dynamo backend compatibility. These are discovery tasks, not reasons to discard the rest of the plan.

Do not copy executable snippets from the export. It contains unverified image names, fake chart URLs and resources, a fictitious netlab operator, incorrect Temporal persistence, and unsupported T4 MIG assumptions. Generate commands from pinned upstream documentation once each compatibility gate passes.

## Research conclusions and better alternatives

### Overall recommendation

Centralize everything in one repository, with a stable primary cluster and independently runnable experiment profiles. Avoid interpreting centralization as one permanently running cluster containing every control plane. Keep both underlays, NICo guest-backed lifecycle and all requested learning tracks; use explicit resource and compatibility gates to select which profiles run together. The two interview use cases remain after platform readiness, as requested.

### Keep, revise and compare

| Area | Research recommendation | Better path or alternative |
|---|---|---|
| Existing cluster and Slinky | Keep and adopt | Verify actual releases and GPU allocation before changes; an idle Slurm queue may not release its worker pod's GPU |
| netlab/SONiC | Keep; remote API and rollback are separate gates | FRR reference topology for debugging; cEOS/eAPI comparison when image access permits |
| Hedgehog second underlay | Keep; use native VLAB on reserved capacity | Test its control-plane/API behavior; use physical endpoints for RDMA/performance evidence |
| kube-ovn | Keep in a controlled profile until current CNI is known | Explicit provider network, VLAN, subnet, gateway and worker-interface mapping |
| Inventory and config tools | Keep NetBox, Nautobot, Peering Manager, Ansible/Jinja2 and Netmiko | For the Exoscale use case, prioritize its requested NetBox path; run Nautobot as a comparison, not simultaneous competing inventory |
| Validation | Keep Batfish and pyATS where platform support is proven | Explicit parser/state assertions when unsupported; report missing coverage rather than false success |
| Go/Temporal/NATS | Keep | File-backed SQLite for the custom development Temporal service; JetStream durable events and idempotent handoff |
| KubeVirt/Redfish | Keep; test ksushy first | Write only contract gaps; dynamic libvirt/sushy is a reference alternative if nesting blocks progress |
| NICo | Keep real guest provisioning target | Separate simulation-only site and zero-DPU guest-backed site; prove boot/agent/inventory contracts |
| BRAVE | Keep as a distinct comparison | Its VirtualBox/EKSA workflow is not a native replacement for KubeVirt Redfish |
| Generic bare-metal reconciliation | Evaluate an alternative, not another required stack | Metal3/Ironic offers a documented VM/sushy route; compare before writing a full low-level provisioner |
| Lustre | Keep advanced storage milestone | TCP first, HPE static CSI evaluation, RDMA later; existing storage remains the baseline for services |
| Network/SR-IOV operators and DRANET | Keep as separate allocation comparisons | One PF/VF/device owner; conventional allocation first, DRA/NRI next on disjoint or sequential pools |
| GPU Operator and GPU DRA | Keep adopted allocation first | Isolated compatibility cluster for DRA where GPUCluster/ClusterPolicy restrictions apply |
| T4 inference | Keep vLLM baseline | Compare direct vLLM with Ray Serve as two backend adapters; validate exact model/kernel versions |
| Dynamo | Keep with explicit hardware gate | Checked v1.6.0 matrix omits Turing; supported GPU or experimental T4 outcome, not promised support |
| KubeRay | Keep | CPU jobs first, bounded GPU worker next; distinguish Ray task scheduling from pod scheduling |
| KAI and Run:ai | Keep separate scheduler/platform exercises | KAI for initial queue/placement learning; full Run:ai in a measured capacity window |
| NVCF | Keep separate development and real-serving outcomes | Validate its simulation profile first if appropriate; simulation does not prove real function inference |
| AICR | Keep CLI generation and validation | Run an additional service only when a concrete API use case needs it |
| Fake GPUs and ATLAHS | Keep distinct | Fake GPU/KWOK tests placement; ATLAHS replays application/network traces; neither proves CUDA performance |
| MPI and torchrun | Keep | Slurm mpirun first; fixed-size c10d/Gloo before elastic recovery and hardware-dependent NCCL/RDMA |

### Specific corrections supported by upstream evidence

- **SONiC support is not uniform.** netlab labels it minimal; its container guide uses docker exec and FRR templates. Restoration and genuine remote API access need their own tests. [Platform matrix](https://netlab.tools/platforms/), [SONiC guide](https://netlab.tools/labs/sonic/).
- **Hedgehog needs a real resource budget.** The documented mesh allocations are about 19 GB RAM, 22 vCPUs and 240 GB disk. VLAB explicitly excludes data-plane/performance validation. These are documented allocations, not measured consumption on this host. [VLAB guide](https://docs.hedgehog.cloud/latest/vlab/overview/).
- **Reuse a Redfish implementation before inventing one.** ksushy documents a KubeVirt provider; verify the exact inventory and boot contract required by the client. NICo's Machine-a-Tron requires a separate simulation-only site, while its zero-DPU feature does not automatically certify a KubeVirt adapter. [ksushy](https://kcli.readthedocs.io/en/latest/#ksushy), [Machine-a-Tron](https://docs.nvidia.com/infra-controller/documentation/reference/development/machine-a-tron-deployment), [NICo zero-DPU](https://docs.nvidia.com/infra-controller/documentation/operations-day-2/managing-vp-cs/flat-vp-cs-and-zero-dpu-hosts).
- **BRAVE and Metal3 solve different parts.** BRAVE provides a VirtualBox-based virtual bare-metal workflow. Metal3/Ironic has a documented VM+sushy quickstart for Kubernetes-native bare-metal reconciliation. The latter is a candidate alternative for generic lifecycle exercises; neither removes the requested NICo track. [BRAVE](https://github.com/RafaySystems/brave), [Metal3 quickstart](https://book.metal3.io/quick-start.html).
- **Storage has a concrete CSI candidate.** HPE's driver mounts existing Lustre filesystems through static provisioning; evaluate its version matrix before selecting it. It does not create the Lustre servers for us. [HPE Lustre CSI](https://github.com/HewlettPackard/lustre-csi-driver).
- **Replay needs durable messaging.** JetStream adds persistence and redelivery to NATS. Acknowledge only after durable handoff and keep side effects idempotent. [JetStream](https://docs.nats.io/concepts/jetstream).
- **SQLite is scoped to the custom Temporal lab.** Preserve the user's choice there; NetBox and NICo have their own database requirements. Installing those systems means accounting for their dependencies rather than silently substituting SQLite. [Temporal](https://docs.temporal.io/temporal-service/persistence), [NetBox database requirements](https://netboxlabs.com/docs/netbox/v4.4/installation/1-postgresql/), [NICo](https://github.com/dsx-ai-factory/infra-controller).
- **Dynamo and vLLM support are separate.** The reviewed vLLM page lists T4; Dynamo v1.6.0's installation matrix does not list Turing. Verify at the selected version, including model precision and attention implementation. [vLLM GPU requirements](https://docs.vllm.ai/en/v0.31.0/getting_started/installation/gpu/), [Dynamo v1.6.0](https://docs.nvidia.com/dynamo/v1.6.0/cli/installation/install-dynamo).
- **Slurm can reserve the T4 while idle.** Its slurmd NodeSet GPU requests and GRES configuration must agree, and the pod allocation must be released before another profile can use the device. [Slinky GPU setup](https://slinky.schedmd.com/slurm-operator/v1.1.0/installation.html).
- **Full platforms have material overhead.** Run:ai 2.24 documents 10 cores/20 GB RAM/50 GB disk for cluster services. NVCF's reviewed staging/demo guidance recommends 16 vCPU/64 GiB for the control plane, excluding GPU workers; this is a sizing recommendation, not a universal minimum. Neither establishes a fit in historical 7–11 GB headroom. Use actual selected-profile requests and measurements. [Run:ai sizing](https://run-ai-docs.nvidia.com/self-hosted/2.24/getting-started/installation/install-using-helm/system-requirements.md), [NVCF sizing](https://docs.nvidia.com/nvcf/overview/infrastructure-sizing).
- **Allocation restrictions are version-specific.** The reviewed GPU Operator DRA workflow disallows concurrent GPUCluster and ClusterPolicy. A namespace boundary does not solve that. Scheduler coexistence itself is not universally forbidden; the requirement is compatible ownership and no duplicate allocation. [GPU DRA](https://docs.nvidia.com/datacenter/cloud-native/gpu-operator/latest/dra-intro-install.html).

### Recommended implementation order

1. Adopt the running cluster and centralize existing projects; collect actual versions, NIC/GPU ownership and resource budgets before retirement.
2. Prove Fabric A's remote configuration and rollback path, inventory rendering, durable workflow/event handling and Kubernetes attachment. Establish KubeVirt/ksushy boot and power behavior.
3. Run Fabric B in its reserved capacity window. Build NICo's isolated simulation and guest-backed stages. Preserve BRAVE as its separately runnable comparison.
4. Validate the T4 baseline and Slurm GPU handoff; run CPU MPI/torchrun, KubeRay and the second serving backend. Add KAI simulation and ATLAHS as separate experiments.
5. Prove hardware verbs traffic, then one SR-IOV/RDMA allocation path, then DRANET/GPU DRA comparisons. Add Lustre TCP/static mounts before RDMA storage.
6. Run AICR generation and the capacity-gated Run:ai, NVCF and supported-hardware Dynamo profiles in separate windows. Keep all original acceptance checks; mark unavailable hardware/access as incomplete or blocked, never passed by simulation.
7. Complete migration cleanup and record platform readiness. Then run both Phase 12 interview use cases. Optional-profile disposition may be documented, but it does not claim that an unexecuted profile is implemented.

### What remains unknown

No live cluster/hypervisor was inspected by this research review. Actual Kubernetes versions, available memory/disk, T4 attachment and driver, mlx5 model and PF/VF exposure, nested KVM, credentials and current deployment requests must be collected in Phase 0. The review is complete as an architectural assessment; feasibility on this specific machine is not yet proven.
