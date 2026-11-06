# Redfish and host lifecycle: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

## Inspect the adapter

```bash
curl --silent --output /dev/null --write-out '%{http_code}\n' \
  http://127.0.0.1:9100/redfish/v1/Systems/bm-01
```

Expect 401 without credentials. The acceptance script reads the two-line credential file at
`/srv/vdc/virtual-baremetal/redfish-credentials`; keep it private. The adapter is a lab HTTP service.
Do not expose it to the LAN as part of this exercise.


## Run the power and lifecycle tests

Reserve bm-01 for these drills; they turn it on and off and cannot preserve arbitrary work inside it.
The guest definition must already exist. Run each separately:

```bash
make acceptance-redfish
kubectl -n virtual-baremetal get vm,vmi
make acceptance-lifecycle
kubectl -n virtual-baremetal get vm,vmi
```

Redfish tests auth, power transitions checked against KubeVirt, stable UUID, disk boot selection and
explicit 501 refusals for unsupported functions. It also restarts the Redfish service. A 200 response
without the matching VMI state would fail the intended test.

Lifecycle tests discovered/provisioning/validating/ready, version-conflict refusal, a failed health check,
quarantine, repair and decommission. It uses a separate `hosts-acceptance.json` store. Success includes
refusing ready while the guest is off, not merely accepting every transition. Decommission ends the drill
with the guest off; both scripts attempt to leave its run strategy Manual.


## Diagnose and clean up

```bash
kubectl -n virtual-baremetal get pods
kubectl -n virtual-baremetal describe vm bm-01
journalctl -u vdc-redfish -n 30 --no-pager
```

Use the acceptance output to distinguish a scheduling/image/KVM failure from a refused lifecycle
transition. A production lifecycle record should not be overwritten with an acceptance store.
Do not delete the guest to erase a failed health result. Inspect its power state and run strategy after
an interrupted test and restore the intended lab state before another test.

Draining currently records a lifecycle decision; it does not evict guest workloads. No PXE provisioning,
BIOS management or virtual media support is established by these tests.
[Adapter and lifecycle details](../../virtual-baremetal.md) · [Project index](../README.md)
