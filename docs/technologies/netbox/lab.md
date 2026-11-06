# NetBox: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.


Run [the connection setup](../connections.md) first. NetBox stores the devices, interfaces, addresses, cable
and routing facts that can be turned into configuration for Fabric A. The database is an input to the
renderer; deploying a NetBox pod alone does not configure a switch.

## Inspect the application and read its inventory

```bash
kubectl -n netbox get pods,svc,pvc
make netbox-inventory
python3 -m json.tool artifacts/netbox/inventory.json
python3 -m json.tool artifacts/netbox/snapshot.json
```

The reader calls the API inside the application pod, then writes local snapshots. It does not edit the
database or switches. Expect two fabric devices and the peer/address facts from `inventory/fabric-a.yaml`.
The snapshot's revision/hash identifies the API-derived input; inspect it before generating a change.
A pod copy/exec error or token error is not an empty inventory you can deploy.

## Open the UI from your laptop

In a servidor terminal:

```bash
kubectl -n netbox port-forward svc/netbox 8000:80
```

In a laptop terminal:

```bash
ssh -N -L 18000:127.0.0.1:8000 r640
```

Visit `http://127.0.0.1:18000`. Credentials are host state under `/srv/vdc/netbox`; retrieve them privately
when needed. Do not paste passwords or tokens into notes or git. Both terminals stay open while browsing;
Ctrl+C closes each forward. No LAN-wide listener is needed.

## Compare the database with the committed fixture

```bash
bin/netbox-to-inventory.sh --check
```

This derives a snapshot and checks the YAML's meaningful values without rewriting the fixture.
Agreement should exit zero. A mismatch should name fields that differ. Decide which source has the intended
change before choosing a write direction. `--write` regenerates the repo fixture and is a separate action.

Advanced tests edit the database and restore fixture values, so run them only against the lab fixture:

```bash
make verify-netbox-source
make verify-inventory-reverse
```

They prove a reader responds to real changes and a comparison can detect disagreement. They write temporary
files/snapshots and temporarily change descriptions. Inspect the final comparison and `git diff` afterward;
a failed cleanup can leave the database or files different.

## Apply routing intent through NetBox

This exercise changes NetBox's advertised-prefix policy, renders it, rolls out to Fabric A, checks the
prefix at the other router, then withdraws it. It assumes the documented fixture is the starting state.
Save unrelated intended changes and make sure no other fabric exercise is running first.

```bash
bin/netbox-routing-policy-drill.sh
./bin/vdc drift check
make verify-netlab
```

Pass means the temporary prefix reached the peer, its withdrawal also reached the peer, and the resulting
configuration matches the intended baseline. A successful API edit without peer verification is incomplete.
On failure, read the drill output and [rollout recovery](../../runbooks.md); do not reseed the database to hide
it. Reseeding can overwrite lab edits and rotates API credentials.

[Application details](../../netbox.md) · [Reverse inventory](../../inventory-reverse.md) · [Project index](../README.md)
