# RDMA: what exists, what each kernel can load, and the emulation profile

Phase 8 asks for the physical-to-VM NIC path to be inspected, for the RDMA modules to be verified per kernel
rather than loaded blindly, and for verbs traffic between two test endpoints. This directory holds the answer
to all three, including the parts that turn out not to be possible here and why.

    bin/rdma-inventory.sh      read-only: modules per kernel, devices, tools, versions
    bin/rdma-soft-roce.sh up   the emulation profile: two endpoints, verbs traffic, both sides' records
    bin/rdma-soft-roce.sh status|down

## The physical path, measured

| where | kernel | mlx5 hardware | modules loaded | ib devices |
|---|---|---|---|---|
| `servidor` (the host) | 7.0.12-1-pve | **none** (the one CX-5 is passed through) | `mlx5_core`, `mlx5_ib` | none |
| VM 101 `k8s-w1` | 6.8.0-147-generic | 0 devices | none | none |
| VM 102 `k8s-w2` | 6.8.0-147-generic | **1 device** | `mlx5_core` only | **none** |
| guests 130, 131, 132 | 5.14.0-611.13.1_lustre.el9 | none (virtio NICs) | none | none |

Three consequences, and they are the reason Phase 8's hardware half is not attempted:

1. **The host has no mlx5 at all.** The only ConnectX-5 in this machine (`15b3:1017` at `0000:5e:00.0`) is
   passed through to VM 102, which is a worker of the adopted cluster. `mlx5_core` and `mlx5_ib` are loaded on
   the host with no device to bind, which is worth knowing when a check reports "driver loaded" as if it meant
   "hardware present".
2. **The one PF that exists has no RDMA device.** On `k8s-w2`, `mlx5_core` is bound to the device and
   **`mlx5_ib` is not loaded**, so `/sys/class/infiniband/` is empty: the NIC is there as an Ethernet device
   and not as an RDMA one. Bringing it up is a change to a node of a cluster that is in use, which `AGENTS.md`
   §6 puts behind an explicit request, so it is recorded here rather than done.
3. **Two endpoints do not exist.** One PF, in one guest, on a cluster that is in use. Even with `mlx5_ib`
   loaded there would be one endpoint, and host-to-host verbs traffic needs two. A second NIC or a second port
   on that card would be needed, and that card is not ours to reconfigure.

## The emulation profile, which does meet the acceptance

The plan allows a software-RDMA profile "if supported by the host kernel", requiring it to be "labelled
functional emulation without hardware performance claims". On `rdma_rxe`:

- every kernel here can load `ib_core`, `ib_uverbs`, `rdma_cm` and `rdma_rxe` (6/6 of the modules checked);
- one device per peer, on the guest's real interface: `rdma link add rxe0 type rxe netdev eth0`;
- the provider reports the port `PORT_ACTIVE` on both sides;
- **verbs traffic between the two guests**: `ibv_rc_pingpong` and `ibv_ud_pingpong`, 1000 round trips each,
  with the client's and the server's own summaries agreeing (8192000 bytes, ~0.10 s per side).

The tools are the distribution's own, pinned to the version it ships (`rdma-core 61.0-2.el9`,
`libibverbs-utils 61.0-2.el9`) rather than whatever a bare install would pick up.

### What it proves, and what it does not

Proven: queue pairs, memory registration, the provider and the libibverbs stack, the reliable-connected and
unreliable-datagram primitives, and a real exchange between two hosts.

Not proven, and not claimed: throughput, latency, congestion behaviour or lossless-fabric operation. The
numbers the tools print (a few hundred Mbit/s, tens of microseconds per iteration) are software-copy numbers
over an ordinary Ethernet path. The plan asks for "observed hardware counters and performance separately from
simulation", and emulation cannot supply the counters: **`rxe` exposes no
`/sys/class/infiniband/rxe0/ports/1/counters` at all on this kernel**, which is stated in the run rather than
worked around.

The teardown path is exercised too, rather than left as the branch nobody runs: `down` removes the rxe device
on both peers and both then report zero links and zero infiniband devices. The pinned packages stay installed,
which is intended: they are the profile.

`rping` is not in `rdma-core` or `libibverbs-utils` on this image, so the RDMA connection-manager handshake is
not exercised. The two pingpong primitives use the same provider without it. Adding that package to exercise
the CM path is a deliberate choice, not something to slip in.

## What would make the hardware half possible

In order: `mlx5_ib` loaded on the one worker that has the PF (a change to a cluster that is in use, so it needs
an explicit request), then a second RDMA endpoint (a second port on that card, or the 82599 that is currently
the retired DRA lab's passthrough NIC), then the plan's steps in order: verbs traffic between the two, only
then SR-IOV or a device plugin, only then Lustre over RDMA, and GPUDirect RDMA last and separately.
