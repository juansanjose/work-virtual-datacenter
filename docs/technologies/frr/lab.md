# FRR: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

## FRR reference pair

```bash
bin/verify-frr-reference.sh
docker exec clab-vdc-frr-r1 vtysh -c 'show bgp ipv4 unicast'
docker exec clab-vdc-frr-r2 vtysh -c 'show bgp ipv4 unicast'
```

Expect Established sessions, r1 learning `10.10.2.0/24` and r2 learning `10.10.1.0/24`, plus a successful
ping across their `10.20.0.0/30` link. This pair is the simpler reference for comparing SONiC behavior.
If containers are absent, `make frr-up` creates them; use `make frr-down` only when you intend to remove
that lab. Do not tear down a shared baseline merely because you finished inspecting it.
