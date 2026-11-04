# Runbooks

Every command below has been run on this host. Nothing here is aspirational: if a
step is not verified it is marked as such.

State lives on the Proxmox pool, not in `/root`:

| Path | What |
|---|---|
| `/srv/vdc/temporal.db` | Temporal's file-backed SQLite database |
| `/srv/vdc/nats/` | JetStream file store (stream `VDC_EVENTS`) |
| `/srv/vdc/intended/<device>.conf` | captured intended configuration per device |
| `/srv/vdc/quarantine/<device>.json` | devices taken out of automatic remediation |

`zfs list lab-ssd` shows the dataset (`lab-ssd/vdc-state` mounted at `/srv/vdc`).

## Fabric A (netlab + containerlab + SONiC)

```bash
make netlab-up        # two-stage deploy, then verify BGP (this is the normal path)
make verify-netlab    # assert both nodes exchange routes
make netlab-down      # remove the fabric
make fabric-redeploy  # down + up: the ONLY supported way to restart a node
make sonic-up         # single-node SONiC lab for poking at one box
./bin/verify-frr-reference.sh   # the FRR reference pair (vdc-frr)
```

**Never `docker stop`/`docker start` a SONiC node.** Measured 2026-11-04: the image's
entrypoint is `/bin/bash` and SONiC's services are started by containerlab's exec
path, so a restarted container comes back with `PID 1 = bash`, zero daemons and
`supervisor.sock refused connection`. The containerlab veth endpoints die with the
container as well, so the inter-switch wire is gone (no `eth1` in the node, no peer
veth on the host). Starting supervisord by hand revives the control plane (26
daemons, `vtysh`, mgmt `eth0`) but not the fabric link. Redeploy the lab.

If a node looks dead, check in this order: container up (`docker ps`), daemons
(`docker exec <node> supervisorctl status | grep -c RUNNING`, expect >= 25), `vtysh`
answering, mgmt link (`./bin/sonic-mgmt-up.sh <node>`), then the fabric itself
(`./bin/vdc fabric status --inventory inventory/fabric-a.yaml`).

## Lab services

```bash
systemctl status vdc-nats vdc-temporal vdc-worker
systemctl restart vdc-worker        # after rebuilding the binary: make build first
sudo ./bin/install-lab-services.sh  # install/reinstall the units from this repo
journalctl -u vdc-worker -n 50      # worker's own log
temporal operator cluster health    # the Temporal frontend
```

The units are in `platform/systemd/`, the NATS config in `platform/nats/nats.conf`,
and the worker is started from `bin/vdc worker`. If Temporal is down, rollouts
submitted through `vdc submit` fail immediately and `vdc react` nacks events (they
are redelivered once Temporal returns, which is the designed behaviour).

## Day-to-day operations against the fabric

```bash
./bin/vdc fabric status --inventory inventory/fabric-a.yaml   # addresses, sessions, RIB
./bin/vdc verify --change changes/add-prefix.yaml             # assertions only, no change
./bin/vdc rollout --change changes/<change>.yaml              # direct rollout (no Temporal)
./bin/vdc submit --change changes/<change>.yaml               # rollout as a workflow
temporal workflow list --limit 10                             # what ran
temporal workflow show --workflow-id vdc-rollout:<change ID>   # the durable history
```

A rollout is idempotent per change ID: the workflow ID is derived from it, so
resubmitting the same change returns the earlier execution's result instead of
starting a second rollout. Use a new change ID for a new rollout.

## The event path

```bash
./bin/vdc drift capture                        # record the baseline (do this after any
                                              # intentional fabric change)
./bin/vdc drift check                          # compare running vs intended, exit 2 on drift
./bin/vdc drift check --publish                # ... and publish vdc.drift.detected
./bin/vdc react --max 1 --max-attempts 3 --cooldown 5s   # react: bounded remediation
./bin/vdc events tail --durable vdc-audit --idle-timeout 15s   # read the stream
./bin/vdc quarantine list                      # who is out of automatic remediation
./bin/vdc quarantine clear --device s1         # return a device to service
```

The contract (stable dedupe IDs, explicit acknowledgement, idempotent handlers) is in
`docs/events.md`; the reasoning for each rule is in the code.

### Drift found

1. `./bin/vdc drift check` to see the differing lines.
2. If it is intentional, `./bin/vdc drift capture` to make it the new baseline.
3. If it is not, `./bin/vdc react --max 1` and read the outcome: `repaired`,
   `already-clean` (the drift was gone by the time remediation ran, e.g. a late
   event), or `quarantined` (see below).

### A device is quarantined

Automatic remediation stops after `--max-attempts` failures and writes
`/srv/vdc/quarantine/<device>.json` with the reason; a `vdc.device.quarantined`
event is published. FURTHER EVENTS FOR THAT DEVICE ARE STILL ACKNOWLEDGED, but the
workflow returns `quarantined` with zero attempts rather than retrying.

```bash
./bin/vdc quarantine list
# fix the underlying problem (device reachable? intended state captured?)
./bin/vdc quarantine clear --device <device>
```

### A rollout fails

The direct path (`vdc rollout`) exits: `0` ok, `1` error, `2` verification failed
(the drill case: canary applied, assertions failed, rollback attempted), `3` change
failed validation. Read `docs/rollout.md` for what rollback does and does not
promise; a rollback that could not restore the device is reported as a failure, not
as success.

### The event stream

```bash
nats --server 127.0.0.1:4222 stream info VDC_EVENTS
nats --server 127.0.0.1:4222 consumer report VDC_EVENTS
```

Consumers are durable and remember acknowledgements: `vdc-agent` (audit tail),
`vdc-remediator` (the reaction worker), `vdc-worker` (an early CLI experiment).
Poison messages (no `id`, unparseable) are acknowledged and reported so they cannot
loop forever; they appear in the consumer's log line, not as a stream backlog.

## Things that are NOT covered here

- No authentication or TLS on NATS (loopback only, lab service).
- No StorageClass in the adopted cluster, so nothing here uses a Kubernetes PV.
- Management is `docker exec` + `vtysh` for SONiC; the boxes do have sshd but that
  path is untested and therefore unclaimed.
