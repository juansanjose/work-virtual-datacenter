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

Also worth knowing: the deployment's own order matters. `kubectl create secret` into a namespace that
does not exist yet fails with `NotFound`, and the only later symptom is
`CreateContainerConfigError` on the pods, which says nothing about the secret. The script now applies
the manifests first and asserts the Secret exists.

## Not done

- **Nautobot.** The plan asks for it as a second, separately selectable profile over the same fixture
  data. NetBox is the one that exists; `platform/netbox/` is deliberately self-contained so Nautobot
  can sit beside it, but nothing for it has been written.
- **NetBox as the drift baseline.** `vdc drift check` compares the devices against the *rendered*
  intended state (`inventory/fabric-a.yaml` through `render.py`), not against NetBox. NetBox is
  currently a readable record, not yet an input to the change engine. That is the natural next step:
  read the intended state from the API so the source of truth is one place.
- **Fabric B / fabric C** are still planned, not built.
