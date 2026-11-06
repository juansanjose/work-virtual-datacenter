# NVIDIA GPU Operator: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

## Inspect the adopted operator and allocatable GPU

```bash
kubectl -n gpu-operator get pods
kubectl get node k8s-w1 -o jsonpath='{.status.allocatable.nvidia\.com/gpu}{"\n"}'
```

Expect one allocatable GPU on k8s-w1. This is an inventory check; follow the vLLM lab for a real allocation and generated response. No operator reconfiguration or cleanup is needed.
