# KubeVirt: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

## Inspect the three views

```bash
kubectl -n kubevirt get kubevirt
kubectl -n virtual-baremetal get vm,vmi
./bin/vdc host list
systemctl is-active vdc-redfish
```

A VM object can be Stopped with no VMI; that is normal. A running guest should have a Running VMI and a
ready virt-launcher pod. An empty lifecycle list means no record in that store, not that KubeVirt is broken.
Inspect `platform/k8s/virtual-baremetal/guest-bm-01.yaml`: Manual run strategy allows BMC-style actions.
