# cert-manager: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

## Inspect certificate reconciliation

```bash
kubectl -n cert-manager get pods
kubectl get certificates -A
kubectl get issuers,clusterissuers -A
```

Inspect readiness and events for any listed certificate. This does not issue a new certificate. The Hedgehog lab supplies the admission integration test; these reads leave no resources to remove.
