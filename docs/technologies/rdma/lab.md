# Software RDMA: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.


Run [the connection setup](../connections.md) first. RDMA verbs let applications register memory and exchange
messages through a provider. The `rdma_rxe` software provider exercises that programming path over ordinary
Ethernet. Its functional success is separate from physical InfiniBand/RoCE capability or performance.

## Discover before loading drivers

```bash
make rdma-inventory
bin/rdma-soft-roce.sh status
```

The inventory script inspects host/guest hardware, modules and devices without loading modules. Find
which PCI device belongs to which VM. The ConnectX-5 belongs to VM102; a loaded host mlx5 module without
an attached device is not a physical RDMA endpoint. The software peers are Lustre guests 131 and 132,
not the adopted workers or their passed-through NICs.

## Create endpoints and exchange verbs traffic

Reserve guests 131/132 for this test. They must be running and reachable with the existing SSH key.
The up path can install tools, load kernel modules and create `rxe0` on each guest's eth0:

```bash
make rdma-soft-roce
bin/rdma-soft-roce.sh status
```

The test runs reliable-connected and unreliable-datagram pingpong exchanges. Pass requires active ports
on both endpoints and matching client/server transfer summaries, with zero failed checks. A successful
`modprobe` or an endpoint existing alone is not the traffic test.

Read any reported numbers as software-emulation results. They do not establish lossless Ethernet,
congestion behavior, hardware latency, line rate, GPUDirect RDMA or Lustre-over-RDMA. RDMA-CM/rping is
not established by the two ibv pingpong tests; the documented image does not include rping in those packages.

## Remove the endpoints

```bash
make rdma-soft-roce-down
bin/rdma-soft-roce.sh status
```

`rxe0` should be absent on both guests. The packages and loaded modules remain installed, so no-link output
can be correct after teardown. A down command's printed success should be followed by status inspection,
especially after an SSH failure. Kernel/provider or port errors require inspecting the guest, not changing
the cluster's passed-through NIC assignment.

[Provider and hardware findings](../../../network/rdma/README.md) · [Project index](../README.md)
