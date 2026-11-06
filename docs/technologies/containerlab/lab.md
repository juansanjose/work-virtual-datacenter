# containerlab: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

## Inspect topology ownership

```bash
docker ps --format "{{.Names}}"
cat network/lab/frr-reference.clab.yml
bin/verify-frr-reference.sh
```

Match the r1/r2 container names and link endpoints to the YAML. Expect the route and ping checks to pass. No resources are created by these commands; use the FRR lab for lifecycle commands.
