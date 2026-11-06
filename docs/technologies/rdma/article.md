# Software RDMA: what this lab teaches

RDMA verbs expose communication primitives such as queue pairs and registered memory. Soft-RoCE provides a software implementation over Ethernet so the API can be exercised without a pair of physical RDMA endpoints.

The RC and UD ping-pong programs prove that both clients exchange verbs traffic. CPU timing and throughput in this setup are not hardware RoCE performance measurements. The inventory also distinguishes modules available for a kernel from devices actually bound and usable.

## A concrete trace

The software profile creates rxe0 on both clients and runs RC and UD ping-pong. Compare the client and server summaries, then remove the endpoints. The absence of hardware counters on this provider is a limitation to record, not a zero-valued performance result.

## Follow the implementation

Start with [network/rdma](../../../network/rdma), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
