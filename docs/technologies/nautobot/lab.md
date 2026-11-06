# Nautobot: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.


Run [the connection setup](../connections.md) first. Nautobot is the second inventory implementation over the
same Fabric A fixture. This lets you compare data models and verify both sources mean the same thing.
It is not a second controller writing to the switches.

## Inspect and derive

```bash
kubectl -n nautobot get pods,svc,pvc
make nautobot-inventory
python3 -m json.tool artifacts/nautobot/inventory.json
python3 -m json.tool artifacts/nautobot/snapshot.json
```

These commands read the API and write local snapshots. Find s1/s2, the management addresses, loopbacks,
interface descriptions and peer ASNs. Compare them with the NetBox snapshots from the previous tutorial.
Different application field names should normalize into the same inventory values.

## Browse the records

On servidor:

```bash
kubectl -n nautobot port-forward svc/nautobot 8001:80
```

On your laptop, in a second terminal:

```bash
ssh -N -L 18001:127.0.0.1:8001 r640
```

Visit `http://127.0.0.1:18001`; keep credentials under `/srv/vdc/nautobot` private. Inspect a device,
its management-only interface, its peer-facing interface and the cable. Close both forwards with Ctrl+C.

## Test agreement and its failure mode

```bash
make verify-inventory-agreement
```

This is a database mutation drill. It reads both sources, temporarily changes Nautobot's fixture interface
description, requires the comparison to fail, restores the fixture description and requires agreement again.
Run it without concurrent UI edits; its restoration assumes fixture values, not arbitrary user changes.
A final zero-failure summary establishes source agreement and a comparison that detects a real difference.
It does not establish device convergence or continuous synchronization between the applications.

If it fails, regenerate both snapshots and read the specific difference. Check authentication and ready
pods before interpreting a missing snapshot as missing inventory. Do not run `make nautobot-up` just to
inspect: deployment/seed operations can rewrite the fixture and credentials.

Cleanup: the drill attempts to restore its description. Re-read both inventories and inspect `git diff`
after interruption; stop the port-forwards when finished.

[Application and model differences](../../nautobot.md) · [Project index](../README.md)
