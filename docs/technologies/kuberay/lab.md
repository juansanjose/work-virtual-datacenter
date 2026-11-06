# KubeRay and Ray Serve: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

## Run the Ray backend acceptance exercise

```bash
make acceptance-inference-ray
kubectl -n inference get icap,pods,services
kubectl get rayservice -A
```

Reserve the single T4 first and inspect tests/acceptance/inference-capacity/ray.sh. The suite creates and removes its request and verifies model output. If interrupted, delete only its InferenceCapacity through vdc and inspect finalizer cleanup before another GPU exercise.
