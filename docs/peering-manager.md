# Peering Manager: routing policy and peer data

The plan keeps Peering Manager in scope for routing policy and peer data (line 39), and treats each
component as an independently runnable profile. Peering is a different model from a device inventory:
autonomous systems, sessions, policies. NetBox and Nautobot hold the devices and addresses; this holds
the peering, in its own namespace, on the same Proxmox pool as everything else.

```bash
./bin/deploy-peering-manager.sh
kubectl -n peering-manager port-forward svc/peering-manager 8002:80
# http://localhost:8002   admin / $(cat /srv/vdc/peering-manager/admin-password)
# API:  Authorization: Token $(cat /srv/vdc/peering-manager/api-token)
```

| piece | where |
|---|---|
| namespace | `peering-manager` |
| application | `peeringmanager/peering-manager:v1.11.1`, one replica, served by nginx-unit on 8080 (8081 is its status listener) |
| database | `StatefulSet` `postgres-0`, 2 Gi claim on the default `proxmox-nfs` class |
| cache and queue | `Deployment` `redis` |
| state on the pool | `/srv/k8s/peering-manager-data-postgres-0-pvc-*` on the host |
| configuration | `platform/peering-manager/configuration.py.tmpl`, rendered on the host into a Secret |
| secrets | `/srv/vdc/peering-manager/{db-password,secret-key,admin-password,api-token,configuration.py}` |

## How this image is configured, and why the deploy script looks unusual

Every other profile here takes its settings from environment variables. This one imports a
**configuration module** and requires `ALLOWED_HOSTS`, `DATABASE` and `SECRET_KEY` from it, plus a
`REDIS` mapping with a `tasks` subsection (the cache and the task queue share Redis with different
database numbers). So the deploy script renders `configuration.py` from a template with the database
password and secret key substituted from files on the pool, and keeps the result in a Secret, because
it holds both.

Two traps, both hit here:

1. **`PEERINGMANAGER_CONFIGURATION` is a module name, not a path.** The image bakes
   `PEERINGMANAGER_CONFIGURATION=/etc/peering-manager/configuration.py` into its environment, and
   `settings.py` passes that value to `importlib.import_module`, so a container configured that way
   fails on every start with
   `ModuleNotFoundError: No module named '/etc/peering-manager/configuration'`. The working pattern is
   the one the project documents: mount the rendered file *over* the image's own
   `/opt/peering-manager/peering_manager/configuration.py` (`subPath`, not a whole-directory mount), and
   leave the variable unset so the default module name applies.
2. **The entrypoint's superuser step needs `SUPERUSER_API_TOKEN`.** Without it the image creates an
   administrator whose API token is the value published in its own documentation
   (`0123456789abcdef...`), which is a credential in a public repository. The deploy script generates a
   random 40-hex token and passes it, so nothing here has a shipped default.

## Verified

`./bin/deploy-peering-manager.sh`, 2026-11-04, exit 0 (`docs/evidence/vdc-peering-manager.txt`):

- the deployment rolled out and the pod serves `GET /login/` with 200 (the container's own access log)
- the entrypoint applied migrations across 18 apps and created the superuser
- the Postgres claim is bound on `proxmox-nfs` and its directory is visible on the host under
  `/srv/k8s/peering-manager-data-postgres-0-pvc-*`
- `GET /api/status/` and `/api/peering/autonomous-systems/` answer to the generated token
- the second deploy run was a no-op apart from a restart, because the rendered configuration hash
  matched what the cluster already had

## What it holds

Seeded from the same fixture as the other profiles (`bin/deploy-peering-manager.sh --seed`), verified
through the API:

| object | what it is |
|---|---|
| two autonomous systems | AS65001 `s1 (spine, fabric-a)`, AS65002 `s2 (spine, fabric-a)` |
| two routers | `s1` at `192.168.121.101` with local AS 65001, `s2` at `.102` with 65002, platform SONiC |
| two direct peering sessions | `s1: 10.1.0.1/30 -> 10.1.0.2/30 AS65002` and its mirror, relationship **Private Peering**, status `enabled` |
| one relationship | `bgp.Relationship` "Private Peering" — a session's `relationship` is a foreign key, not a string |

One session row per direction, because that is how the model works: a session is described from a
router outward, so s1's row is what s1 does with s2 and s2's row is its own record of the same wire.

## Verified

`./bin/deploy-peering-manager.sh --seed`, 2026-11-04, exit 0
(`docs/evidence/vdc-peering-manager.txt`):

- the deployment rolled out and the pod serves `GET /login/` with 200 (its own access log)
- the entrypoint applied migrations across 18 apps and created the superuser
- the seed created 2 autonomous systems, 2 routers and 2 sessions with `problems=none`
- the API answers to the generated token: `autonomous-systems=2`,
  `direct-peering-sessions=2`, `routers=2`, and each session names both addresses, the remote AS and
  `enabled`
- the Postgres claim is bound on `proxmox-nfs`, its directory visible on the host under
  `/srv/k8s/peering-manager-data-postgres-0-pvc-*`

Model facts read out of the pinned image rather than assumed, each of which cost a cycle: a session
carries both sides (`local_autonomous_system`/`local_ip_address` and `autonomous_system`/`ip_address`);
`status` is a choice field; `relationship` is a `ForeignKey` into **`bgp.Relationship`** (name, slug,
colour) and assigning `"private"` raises `ValueError: ... must be a "Relationship" instance`; and a
`Router` needs name, hostname and status before it can hold a local AS.

## As an input, not just a record

`make peering-manager-sessions` reads the sessions out of the API into `artifacts/peering-manager/`,
and `make verify-peering-manager` (12 checks) makes them load-bearing:

| check | what it means |
|---|---|
| 1-2 | the reader produced a list, and the snapshot is content-addressed like the inventory ones |
| 3 | every session names a node the inventory has, and every node has a session |
| 4 | both sources agree on local ASN, peer address and the local source address, field for field |
| 5 | every session Peering Manager calls `enabled` is `Established` on the device with that remote AS |
| 6 | and no `Established` neighbour exists that Peering Manager does not list |
| 7 | **positive control**: disabling a session must move the revision, must make the comparison fail, and re-enabling must restore it |
| 8 | reading it changes no device: both running configurations are compared before and after |

The division of labour is deliberate: NetBox owns *what a device is and what it advertises*, Peering
Manager owns *who we peer with, from where, to where, and whether it should be up*. Copying the
prefixes here would only make a second thing to keep in step.

One trap, found by the drill rather than by reading the docs: **a session cannot store its peer as a
`/32`.** Peering Manager validates that both ends sit in the same subnet, so the peer carries the
link's prefix (`10.1.0.2/30`). Seeded the other way it created fine and then refused every later
`PATCH` with `10.1.0.1/30 and 10.1.0.2/32 don't belong to the same subnet`. The reader strips the
prefix, because a device reports a peer as a bare address.

## Not done

- **The engine still does not *generate* the neighbour configuration from here.** The check makes the
  two sources agree and fails when they do not; the rendered artifact still takes its `neighbor`
  lines from the inventory. Making Peering Manager the generator would be the next step, and it would
  mean deciding which source wins when they disagree.
- **Live session state is not polled.** Peering Manager can poll BGP session state through NAPALM; the
  routers are recorded with the SONiC platform but no polling credentials, so `bgp_state` is empty and
  the fabric's real session state still comes from `vtysh` in `bin/verify-netlab-sonic-bgp.sh`.
- **PeeringDB sync is off** (no external access from the lab, and nothing here needs it).
- **`bgp_state` stays empty** because polling is off; the live state in check 5 comes from `vtysh`,
  which is the measurement that matters and does not depend on credentials on the routers.