# SONiC: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

## Optional standalone SONiC sandbox

`network/lab/sonic-node.clab.yml` defines a separate raw SONiC node. If you want to explore its DBs,
daemons and management interface without reconfiguring Fabric A, use `make sonic-up`, then
`make verify-sonic`. Creating it changes host container/network state. Its verifier tests node health;
a standalone switch does not establish BGP route exchange between switches. If you created this sandbox,
`make sonic-down` removes it when finished. Do not remove someone else's running sandbox.
