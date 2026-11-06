# Slinky: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

## Trace a NodeSet to a worker

```bash
kubectl -n slurm get nodesets -o wide
kubectl -n slurm get pods -o wide
cat platform/k8s/slurm/nodeset-cpu.yaml
```

Find the workers and their placement. Continue with the Slurm lab to inspect registration and run a job. Reading these resources leaves nothing to remove.
