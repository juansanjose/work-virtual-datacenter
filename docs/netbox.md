# NetBox: the inventory as a source of truth

The fabric is described once, in `inventory/fabric-a.yaml`, and two things are built from it: the
running SONiC configuration (`network/ansible/render.py`, checked by `bin/verify-render.sh`) and a
NetBox instance that can be queried over HTTP. The point is that "what the inventory says" and "what
the devices run" are two readings of the same file rather than two documents that drift apart quietly.

NetBox runs **in the adopted cluster**, in a namespace of its own, with its database on the Proxmox
pool. Nothing in the cluster's existing releases is touched.

## Run it

```bash
./bin/deploy-netbox.sh --seed        # deploy, wait, load inventory/fabric-a.yaml, then read it back
```

Idempotent: manifests are applied, secrets are generated only if absent, and the seed uses
`get_or_create` on natural keys. The script's exit status is the API check's, so it fails if the
inventory cannot be read back through the API.

Reach the UI or the API:

```bash
kubectl -n netbox port-forward svc/netbox 8000:80
# http://localhost:8000   admin / $(cat /srv/vdc/netbox/admin-password)
# API:  Authorization: Bearer $(cat /srv/vdc/netbox/api-token)
```

| piece | where |
|---|---|
| namespace | `netbox` (its own; the adopted releases keep theirs) |
| NetBox | `netboxcommunity/netbox:v4.7.4-5.1.1`, one replica, migrations + superuser on first start |
| database | `StatefulSet` `postgres-0`, 2 Gi claim on the default `proxmox-nfs` class |
| cache | `Deployment` `redis`, no volume |
| state on the pool | `/srv/k8s/netbox-data-postgres-0-pvc-*` on the host |
| secrets | `/srv/vdc/netbox/{db-password,secret-key,admin-password,api-token-pepper,api-token}` |
| fixture | `inventory/fabric-a.yaml` -> JSON on the host -> `manage.py shell` in the pod |

Secrets are generated on the host by the deploy script and never committed; the manifests only
reference the Secret by key. The API token is rotated every seed run, because NetBox keeps only a
peppered digest of a token's secret and the plaintext exists only at creation time.

## What it holds

Seeded from the fixture, verified through the API:

- site `lab fabric-a`
- a **config context** `fabric-a options` carrying the fabric-wide design decisions and the metadata
  that names the fabric, attached to that site
- a **JSON custom field** `fabric_facts` on every device: its ASN, role, container and router id
- devices `s1`, `s2` (role `spine`, manufacturer SONiC, type VS), each with its management address as
  its out-of-band IP, description naming its container and AS
- interfaces per device: `Loopback0` (`10.0.0.1/32`, `10.0.0.2/32`) and `Ethernet0`
  (`10.1.0.1/30`, `10.1.0.2/30`)
- ASNs 65001 and 65002, in the private RIR
- prefixes: the management, underlay and loopback pools
- one cable between the two `Ethernet0` ports

## Verified

`./bin/deploy-netbox.sh --seed`, 2026-11-04, exit 0: authenticated to the API with the `Bearer`
scheme, and `devices=2 interfaces=4 ip-addresses=6 asns=2 cables=1 prefixes=3`. The output, the image
digests and the pool directory are in `docs/evidence/vdc-netbox.txt`.

## Traps (each cost a debug cycle; the error text is the tell)

1. **A Service named `redis` breaks NetBox on startup.** Kubernetes injects `<SVCNAME>_PORT` into every
   pod in the namespace, so NetBox read `REDIS_PORT=tcp://10.233.49.118:6379` and died with
   `ValueError: invalid literal for int() with base 10: 'tcp://10.233.49.118:6379'`. Fix: set
   `REDIS_PORT: "6379"` explicitly; a defined variable wins over the injected one.
2. **An ASN needs an RIR.** Without one the seed fails with
   `null value in column "rir_id" of relation "ipam_asn" violates not-null constraint`. Fix: create the
   private RIR first.
3. **The pepper variable is the singular one.** Token creation without a pepper raises
   `ValueError: API_TOKEN_PEPPERS is not defined`. The plural form takes a JSON map keyed by integers,
   which an environment variable cannot express, so the variable to set is `API_TOKEN_PEPPER_1`.
4. **A v2 token is not the secret on its own.** Presented as `Bearer <secret>` the API answers
   `{"detail":"Invalid v1 token"}`: the server picks the token version by whether the value starts with
   `nbt_`, then finds the row by the short key. The credential is `Bearer nbt_<key>.<secret>`.
5. **Deleting the claim before the pod does not work.** The `pvc-protection` finalizer holds the claim
   while a pod mounts it, so the delete hangs instead of failing. Unrelated to NetBox but hit here
   first.
6. **A seed can write a state its own API rejects.** The seed set `oob_ip` at the ORM level, which
   skips validation; NetBox then refused *every* API write to those devices with `the specified IP
   address (192.168.121.101/24) is not assigned to this device`. The cause is a rule worth knowing:
   an out-of-band address must be assigned to an interface of that device. A `mgmt_only` port carrying
   it satisfies the rule, and is the same shape the Nautobot profile needs for the same fact. The
   lesson generalises: an ORM seed can create rows the REST API will not accept back, so exercise a
   write through the API, not only a read.

Also worth knowing: the deployment's own order matters. `kubectl create secret` into a namespace that
does not exist yet fails with `NotFound`, and the only later symptom is
`CreateContainerConfigError` on the pods, which says nothing about the secret. The script now applies
the manifests first and asserts the Secret exists.

## NetBox as the input to the change engine

The gap this closes: until now NetBox was a readable record and the change engine read the YAML
fixture, so "source of truth" was a claim rather than a property.

```bash
make netbox-inventory       # NetBox API -> artifacts/netbox/inventory.json + snapshot.json
make verify-netbox-source   # the proof, including a positive control
make render-from-netbox     # install the intended state the drift check uses, from NetBox
```

`platform/netbox/to_inventory.py` runs inside the container (the API is only reachable there), reads
the API, and emits the same inventory shape the renderer already consumes:

| fact | where it comes from |
|---|---|
| fabric name, provider, management path, fabric-wide options | a **config context** (`fabric-a options`) attached to the site |
| ASN, role, container, router id | a **JSON custom field** (`fabric_facts`) on each device |
| device name, management address | the device and its out-of-band address |
| loopback, interfaces, addresses | the interfaces and the addresses attached to them |
| peer relationships | the cable between the two interfaces |
| pools | the prefixes, named by their descriptions |

Two mechanisms because NetBox has two: a config context is for facts about the fabric, a custom field
is for facts about a device. NetBox 4.7 has **no per-device local context data** -- the API still
shows a `local_context_data` key, but no model holds it and assigning the attribute is silently
ignored, which is how the first attempt produced a reader that refused to emit anything.

**It refuses rather than guessing.** Every required value is looked for and its absence is an error
naming the device and the field. A database with a missing field produces an inventory that renders
and then configures a device wrongly, so an incomplete source of truth is a failure, not a partial
success. The reader also refuses when two devices' config contexts disagree.

**The snapshot is the input revision** (`artifacts/netbox/snapshot.json`): the counts, the hash of
the inventory it describes, and a revision string derived from that hash (`netbox/1bbe8ff98e87`).
It is content-addressed on purpose: an earlier version recorded a fetch time and the newest
`last_updated`, which meant a re-read of unchanged data dirtied the tree and a write-and-revert drill
left the snapshot modified. Measured since: a write-and-revert now leaves the file byte-identical. `bin/netbox-inventory.sh` writes the inventory text verbatim
and then re-hashes the file against the reader's claim, so the snapshot cannot describe an inventory
that was not the one written.

**Verified** (`docs/evidence/vdc-netbox-source.txt`, 8 checks, 0 failures):

1. the reader derives an inventory, and the snapshot matches the bytes on disk
2. the derived inventory equals `inventory/fabric-a.yaml` field for field: 0 differences
3. rendering from NetBox produces the *same artifact hashes* as the fixture: s1 `80f720a6c5ab…`,
   s2 `cb6d08b0b78c…`
4. **positive control**: changing `s1:Ethernet0`'s description through the API changes the derived
   inventory and the rendered artifact, and reverting restores both. Without this, check 3 could pass
   for a reader that ignored NetBox entirely
5. both devices' running configurations are byte-identical throughout: the drill edits the inventory,
   never the fabric
6. after the revert the derived inventory matches again and `vdc drift check` is still clean

And the change the plan actually asks for, authored in NetBox and taken to the peer
(`bin/netbox-routing-policy-drill.sh`, 12 checks, `docs/evidence/vdc-netbox-routing-policy.txt`): add
`10.1.0.0/30` to s1's advertisements through the API, snapshot the new revision, render it (the
artifact goes from 19 to 20 significant lines), generate the change from the manifest, roll it out
canary-first, see it in s2's BGP table as `10.1.0.0/30 via 10.1.0.1`, then author the old value back
and watch the engine converge in the other direction. The walkthrough is in
`docs/demos/exoscale-network-change.md`, chain entry D.

## Not done

- **Nothing compares NetBox with Nautobot.** Both are seeded from the same fixture by two scripts
  (`docs/nautobot.md`), but no check asserts that they agree. The reader for Nautobot does not exist;
  a reconciliation would be the obvious next step.
  **Update: this is now done.** `platform/nautobot/to_inventory.py` derives the same inventory from
  Nautobot and `make verify-inventory-agreement` compares the two with a positive control that makes
  them disagree on purpose (9 checks, `docs/evidence/vdc-inventory-agreement.txt`).
- **The direction is still fixture -> NetBox.** `inventory/fabric-a.yaml` is what the repository
  commits and NetBox is seeded from it, so NetBox is a faithful mirror today rather than the place a
  human authors a change. Authoring in NetBox and generating the fixture for review is what would make
  it upstream, and it is not done.
- **Fabric B** is implemented through netlab; this NetBox fixture describes Fabric A only.

