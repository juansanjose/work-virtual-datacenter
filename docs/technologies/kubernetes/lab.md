# Kubernetes: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

## Inspect the adopted cluster

```bash
kubectl get nodes -o wide
kubectl get pods -A
kubectl get storageclass
```

Expect all three adopted nodes Ready. Investigate non-ready pods with describe and events. These reads need no cleanup. Continue with the NFS lab for a temporary workload.
