# Peering Manager: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.


Run [the connection setup](../connections.md) first. Peering Manager stores intended ASNs, routers and peer
sessions. The lab compares those records with the inventory and the live switches. The Go engine still
renders neighbor configuration from its fabric inventory; Peering Manager is a checked input, not the
switch manager.

## Read authored sessions

```bash
kubectl -n peering-manager get pods,svc,pvc
make peering-manager-sessions
python3 -m json.tool artifacts/peering-manager/sessions.json
```

The reader writes a snapshot from the API. For each peer, identify the local router, remote address and
remote ASN. Compare with `inventory/fabric-a.yaml` and:

```bash
./bin/vdc fabric status --inventory inventory/fabric-a.yaml
bin/verify-peering-manager-source.sh --no-drill
```

The no-drill comparison does not edit peer records or devices; it writes/reads comparison artifacts.
Pass means the authored sessions agree with the fixture and live BGP. It does not prove a route was learned;
use Fabric A's received-route and traffic checks for that.

## Browse it

On servidor:

```bash
kubectl -n peering-manager port-forward svc/peering-manager 8002:80
```

On your laptop:

```bash
ssh -N -L 18002:127.0.0.1:8002 r640
```

Visit `http://127.0.0.1:18002`. Host credentials are under `/srv/vdc/peering-manager`. Close both
forwards with Ctrl+C.

## Prove it catches bad intent

```bash
make verify-peering-manager
```

This full drill temporarily changes fixture peering data, requires disagreement, then restores it and
rechecks. Run it in a lab window without concurrent database edits. Its successful negative control shows
that a wrong ASN cannot silently look consistent. It does not apply that wrong ASN to the device.

On failure, inspect the authored session, derived JSON, fixture and live summary separately. Restore the
intended database record before rerunning the no-drill comparison; a re-seed is not a substitute for
understanding which source differs.

[Application details](../../peering-manager.md) · [Project index](../README.md)
