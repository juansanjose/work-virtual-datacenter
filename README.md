# Virtual datacenter learning lab

A working Go/Python network orchestration and Kubernetes lab on `r640`. Start with the [technology articles and labs](docs/technologies/README.md): each technology has its own folder, explanation, commands, expected result and cleanup.

The adopted cluster is VMs 100–102. Fabric A and Fabric B use SONiC through netlab/containerlab; FRR provides a reference pair. NetBox, Nautobot and Peering Manager supply inventory exercises. The Go engine provides validated rollout, canary checks, rollback, drift, leases and provenance; Temporal persists local workflows in SQLite and NATS JetStream carries events.

Kubernetes exercises cover NFS persistence, Slinky/Slurm CPU jobs, GPU Operator, cert-manager, vLLM and KubeRay. KubeVirt and a limited Redfish adapter exercise host lifecycle. Dedicated guests provide Lustre, a separate CSI evaluation and software RDMA. Hedgehog is an API/controller exercise. ATLAHS runs a bounded paired simulation case study.

## Use the lab

Connect with the [setup guide](docs/technologies/connections.md). Run `make help` to inspect targets. `make verify-all` checks only the FRR/netlab/VM102 baseline; mutation drills are separate and must run without competing writers.

Read [current validation](docs/validation-2026-11-06.md), [compatibility](docs/compatibility.md) and [retirement status](docs/retirement.md). Historical evidence under `docs/evidence/` records past runs; it is not a claim that every feature works today.

## Put the pieces together

- [Network change orchestration interview demo](docs/demos/exoscale-network-change.md): source of truth, reviewed configuration, canary rollout, peer verification and rollback.
- [Inference control-plane interview demo](docs/demos/together-inference-capacity.md): declarative request, reconciliation, serving, health and cleanup.

Implementation remains under `cmd/`, `internal/`, `bin/`, `network/`, `platform/` and `simulation/`. `versions.yaml` records retained components. Credentials and runtime data belong outside Git. Planned-only integrations have been removed; Git history preserves the earlier exploration.
