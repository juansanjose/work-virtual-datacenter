# Decisions

Two kinds of entry: rulings from the user (authoritative, quoted) and engineering
calls made while implementing (marked as such, so they can be overruled).

## Rulings from the user (2026-11-04)

1. **"Centralize the repository, but use independently runnable profiles."**
   One tree; every experiment deploys and tears down on its own. Centralizing is
   not one permanently-running super-cluster, and no profile may assume a
   dependency another profile happens to have installed.
2. **"Test ksushy's KubeVirt support before writing a Redfish adapter."**
   The Redfish track starts with kcli's ksushy against a real KubeVirt guest. A
   minimal adapter to the KubeVirt API is written only for the specific contract
   gaps ksushy measurably fails, and those gaps are named.
3. **"Keep NICo, with separate simulation and guest-backed sites."**
   Machine-a-Tron mock hosts live in a simulation-only NICo Core site with its own
   state. Guest-backed lifecycle is a second, separate site. Simulated BMC
   overrides never mix with guests that have real disk and boot effects.
4. **"Keep BRAVE as a comparison; evaluate Metal3/Ironic for Kubernetes-native
   provisioning."**
   BRAVE stays a distinct track (VirtualBox/EKSA, VM operations not Redfish). Its
   lifecycle is compared against KubeVirt/ksushy, NICo and a Metal3/Ironic
   evaluation using the same discovery/power/boot/provision/release checklist.
   BRAVE is not treated as a KubeVirt or NICo adapter.
5. **"Budget Hedgehog, Run:ai and NVCF separately."**
   Each gets its own measured resource window and its own profile. None is
   allowed to depend on headroom that another profile is holding. Documented
   sizes to start from: Hedgehog VLAB ~19 GiB RAM / 22 vCPU / 240 GB; Run:ai
   2.24 cluster services ~10 cores / 20 GiB / 50 GB; NVCF control plane
   (staging guidance) ~16 vCPU / 64 GiB. Fabric B can be defined without being
   resident.
6. **"Start T4 inference with vLLM; the reviewed Dynamo version does not list T4
   support."**
   `inference/vllm/` is the first working baseline on the T4 (model + precision
   chosen against measured VRAM). Dynamo stays on a supported-hardware path or is
   labelled an explicitly experimental T4 trial; runtime support is never
   inferred from an API GPU-name enum.
7. **"Use JetStream for durable events and evaluate HPE Lustre CSI."**
   Health/drift events go to file-backed NATS JetStream streams with durable
   consumers, explicit acks, dedup and replay; core NATS alone does not provide
   the promised behaviour. Lustre clients are evaluated through HPE's CSI driver
   as static provisioning over a pre-created filesystem (it does not create the
   Lustre servers).

## Engineering calls made here (overrule freely)

| Call | Why | How to reverse |
|---|---|---|
| Fabric A starts with an **FRR reference pair**, not SONiC | The SONiC VS image is not obtainable from this host today (see `docs/inventory.md` gates), and the plan itself asks for an FRR topology to isolate topology faults. A verified two-router BGP baseline exists now; SONiC is still the required profile | deploy a SONiC profile once a legitimate image is available; the FRR pair then only ever serves as the isolating baseline |
| **No new guest/VMs created yet** | 8.5-10 GiB available against 96 GiB held by VMs 101/102. Creating a lab cluster now would either thrash the adopted cluster or produce a cluster too small to demonstrate anything | clear a capacity window (shrink or stop 101/102 deliberately, or add RAM), then provision from `inventory/lab.yaml` |
| Existing labs 110-113 / 120-122 stay **stopped and unmodified** | Their disks and configs are migration sources; the plan's Phase 1B says recover-then-retire, and retirement follows validated replacement | start one only to recover state that exists nowhere else, and return it to stopped state |
| The FRR image's daemons/config are **bind-mounted with host-side `chown` to frr:frr (100:101)** | The image entrypoint starts watchfrr from `/etc/frr/daemons` (ships `bgpd=no`) *before* containerlab runs `exec`, and an exec-time `frrinit.sh reload` gets SIGKILLed (rc=137), restarting the container and destroying the veth endpoints | see the header comment in `network/lab/frr-reference.clab.yml` |
| A command refusal is detected from the device's **`%` output convention**, not from vtysh's exit code | Measured: `no ip route 10.55.55.0/24 blackhole` on a route that is not configured makes FRR print `% Refusing to remove a non-existent route` and **exit 0**, so a rollout was recorded as applied for a change the device had refused. `no ip route 10.1.0.0/30` (an incomplete statement) exits 1, which is why an exit-code check looked sufficient. The first implementation matched a *list* of known messages and missed this one | `looksLikeFailure` in `internal/devices/sonic.go`; a list can be restored there, and the two unit tests that pin the rule are in `internal/devices/sonic_test.go` |
| A device refusal is **not retried**, while a transport failure is | A refusal is deterministic: the same commands will be refused again, so a retry produced three identical refusals, a slower failure and a noisier trail. The distinction is the `devices.ErrRejected` sentinel | `applyWithRetry` in `internal/workflow/rollout.go`; remove the `errors.Is` branch to retry everything |
| A refusal has to be **re-marked after the activity boundary** (`refusalType` in `internal/temporalwf/rollout.go`) | The sentinel does not survive Temporal: the client receives an `ApplicationError` and `errors.Is(err, devices.ErrRejected)` is false there, so the engine's no-retry branch never fired on the live path and the refused command was attempted three times. The in-process unit test could not see this, which is why the property is also asserted by the live drill | `refusal`/`unwrapRefusal` in `internal/temporalwf/rollout.go`; the activity returns a non-retryable error typed `device-rejected`, and the activity-backed device translates it back |
| One writer per device via **leases on the Proxmox pool** (`/srv/vdc/leases`), taken by the rollout | A deployment identity makes replays safe but says nothing about two *different* deployments of the same devices: they have different IDs, so nothing stopped them interleaving commands on one switch. A lease file survives a worker restart, is visible to an operator with `vdc lock list`, and self-heals by TTL | `internal/lease/`; the TTL is the `LeaseTTL` field of `RolloutRequest` (default 15m) |
| `verification` asserts **received RIB, not session state** | An Established eBGP session with no inbound policy carries zero routes (FRR >= 7.4 default). Asserting the session passes while the fabric learns nothing | n/a - this is the point, not a workaround |
