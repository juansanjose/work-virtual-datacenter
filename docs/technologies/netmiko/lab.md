# Netmiko: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

## Compare transports and restore the baseline

```bash
make verify-python
./bin/vdc drift check
make verify-netlab
```

This changes s2 temporarily. Reserve Fabric A, inspect the script, then expect a zero-failure summary and clean drift. If interrupted, inspect running configuration and the intended baseline before retrying.
