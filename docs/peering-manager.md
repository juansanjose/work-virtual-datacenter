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

## Not done

- **No peering data is loaded.** The autonomous-systems list is empty: this profile runs, its API
  authenticates, and its schema is migrated, but the fabric's two ASNs (65001, 65002) and the session
  between `10.1.0.1` and `10.1.0.2` have not been seeded into it. That is the next step for this
  profile, and it is not claimed here.
- **Nothing reads it yet.** No part of the change engine consults Peering Manager, so routing policy
  lives in `inventory/fabric-a.yaml` and in the rendered artifacts, not here. The reason to seed it is
  to have the peering described in a system built for it before deciding whether the engine should read
  it.
- **PeeringDB sync is off** (no external network access from the lab, and nothing here needs it).