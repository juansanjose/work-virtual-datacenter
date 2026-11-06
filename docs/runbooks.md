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
make deploy-worker                  # rebuild AND restart the worker (this is the one to use)
systemctl restart vdc-worker        # only if you already built
sudo ./bin/install-lab-services.sh  # install/reinstall the units from this repo
journalctl -u vdc-worker -n 50      # worker's own log
temporal operator cluster health    # the Temporal frontend
```

**`make build` is not enough.** The worker owns the activities, so it owns the rules the
activities apply (including how a restore is verified). Measured: after a change to the
comparison rule, `make build` left the previous binary running, the worker reported six
FRR-owned lines as "unexpected" after a restore, treated a successful restore as failed,
and quarantined a healthy device after three attempts. Build and restart together.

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

## Rendering: from the inventory to the device

```bash
make render            # validate the inventory, render it, install it as intended state
make render-check      # do not write: exit 2 if the artifacts are stale
make verify-render     # determinism, validation, diffs, staleness, rendered == running
make change-from-artifact                       # manifest -> changes/rendered-<revision>.yaml
./bin/vdc submit --change changes/rendered-<revision>.yaml   # deploy the reviewed artifact
```

Removals are part of the picture now: the engine reconciles a configuration step against the
device, so what the artifact does not contain is taken away as well as what it does. A removal
still has to be stated explicitly in a hand-written change if you want that form
(`changes/withdraw-link-prefix.yaml` is the worked example), and the rules for what may be
negated are in `docs/rollout.md`.

Details, including what validation catches and what is deliberately not implemented yet,
are in `docs/rendering.md`. The short version: `inventory/fabric-a.yaml` is the source of
truth, `network/ansible/templates/frr.conf.j2` is the only writer of configuration, and
the rendered config is what `vdc drift check` compares the devices against. Exit `3` means
the inventory is invalid and nothing was rendered at all.

## The Python device adapter (SSH)

```bash
PY=/root/.venvs/netlab/bin/python
make verify-python                                   # 10 checks, incl. cross-implementation
$PY network/ansible/device_ops.py read --device s1 --command "show bgp summary"
$PY network/ansible/device_ops.py verify --device s1 --intended /srv/vdc/intended/s1.conf
$PY network/ansible/device_ops.py snapshot --device s1 --out /tmp/s1.conf
```

It needs the operator account to be able to drive FRR, which is a netlab step rather than a
given: `netlab config operator-ssh` (run from `network/netlab`, and part of `make netlab-up`).
Without it, SSH login succeeds and every vtysh call fails with a permission error. Details and the
transport facts are in `docs/python-adapter.md`; the password comes from `VDC_SSH_PASSWORD` or from
the lab's generated netlab state, never from this repository.

## When the device refuses a command

FRR marks every command it rejects with `%` at the start of a line, and **its exit code is not the
verdict**: `no ip route 10.55.55.0/24 blackhole` on a route that is not configured prints
`% Refusing to remove a non-existent route` and exits 0. `vdc` therefore treats any `%`-prefixed line
in a configuration session as a refusal, reports the device's own words, and fails the rollout without
retrying (a refusal is deterministic; a transport failure is not).

What an operator sees:

```
apply rejected on s1: apply on s1: the device rejected a command: % Refusing to remove a non-existent route
```

and the rollout then rolls back and holds the baseline assertions. If you are looking at a device by
hand, remember that `configure terminal` + `-c <command>` exiting 0 proves nothing on its own: read
the output, or apply the intended state with `vdc` and let it verify.

## Who may write to a device right now

A rollout takes a lease on every device it will touch before it reads one, and releases it afterwards;
`vdc lock` is the operator's half of that.

```bash
vdc lock list                                            # who holds what, expired ones included
vdc lock take --device s1 --owner "maintenance:juan" --ttl 30m   # hold the fabric yourself
vdc lock release --device s1 --owner "maintenance:juan"
```

Leases live in `/srv/vdc/leases/<device>.json` (the Proxmox pool, with the rest of the lab's state).
Three things about them are worth knowing before an intervention:

- A deployment that finds a device leased **refuses without reading or writing anything** and says
  who holds it. Proved by hashing the devices' running configurations before and after
  (`bin/verify-lease.sh`).
- Only the owner can release, so a late release cannot free somebody else's lease. If a rollout died
  and left one behind, `vdc lock list` shows it as `EXPIRED (takeable)` and the next deployment takes
  it over, recording who had it.
- The TTL is 15 minutes for a rollout. A wedged lease therefore self-heals, but not immediately: if
  you need the fabric now, `vdc lock release --device X --owner <the holder printed by lock list>`.

## The merge-triggered deployment entry point

```bash
make verify-deploy                            # 16 checks: refusals, a deployment, a replay
./bin/vdc deploy --event EV.json --signature-file EV.sig \
  --secret-file /srv/vdc/webhook-secret --dry-run     # decide and check, deploy nothing
./bin/vdc deploy --event EV.json --signature-file EV.sig --secret-file /srv/vdc/webhook-secret --json
./bin/webhook-event.py --out EV.json --sig-out EV.sig --secret-file /srv/vdc/webhook-secret \
  --commit "$(git rev-parse HEAD)" --pr 42 --merged --base main    # craft a realistic event
```

Order is the design: authenticate, decide against the policy, pin the artifacts to the commit, check
the fabric against its baseline, then deploy under an identity derived from the repo, the commit and
the artifact revision. Exit codes: `1` credential or configuration failure, `2` the baseline check
failed, `3` the policy or the reviewed-bytes check refused, `0` otherwise. The policy and what it
does not cover are in `docs/deployment.md`; the webhook secret lives outside the repository
(`/srv/vdc/webhook-secret`) and is never a flag value.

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
# and if the device is still drifting, the automatic path cannot help: the same
# observation deduplicates against the event that already failed. Start it by hand:
./bin/vdc remediate --device <device>
```

`vdc remediate` runs the same workflow, with the drift as it is now, under a workflow ID
that is deliberately not derived from the observation, because a human action is not an
observation. It exits `2` if the outcome is not `repaired` or `already-clean`.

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

## Reaching the cluster nodes

Root SSH is denied on all three VMs. The operator account is not:

```bash
ssh -i /root/.ssh/kubeovn_lab ubuntu@192.168.1.61 'sudo bash -s' <<'EOF'
  systemctl is-active kubelet
EOF
```

`192.168.1.60` is `k8s-cp1`, `.61` is `k8s-w1`, `.62` is `k8s-w2`. On a NotReady node the first question
is `systemctl is-active kubelet`, because a NotReady node's object cannot tell you when it broke: the
lease and condition timestamps stop moving at the moment the kubelet stops renewing them. On 2026-11-04
`k8s-w1` turned out to have a **disabled** kubelet (stopped deliberately on Oct 04, not crashed), and
`sudo systemctl enable --now kubelet` had it Ready in fifteen seconds with its gpu-operator pods and
`nvidia.com/gpu: 1` advertised. The VMs also have a serial console (`serial0: socket`) but no QEMU guest
agent, and `qm terminal` needs a TTY, so ssh is the practical path.

## Things that are NOT covered here

- No authentication or TLS on NATS (loopback only, lab service).
- Cluster storage exists now: `proxmox-nfs` is the default StorageClass and volumes are directories on
  the Proxmox pool (`/srv/k8s`), so a claim's bytes can be read from the host. `make verify-storage`
  and `docs/storage.md`.
- The Go driver manages SONiC through `docker exec` + `vtysh`. The Python adapter uses
  Netmiko over SSH with the netlab-provisioned admin account; its cross-implementation
  and write-path evidence is in `docs/evidence/vdc-python-adapter.txt`.
- Rendering is Jinja2 driven by `network/ansible/render.py`; there are no Ansible playbooks. The Python adapter is `network/ansible/device_ops.py`. No Batfish pre-change
  analysis and no pyATS parser checks either. See `docs/rendering.md` for the full list of
  limits rather than assuming a component exists because it is in the plan.

## VM102 host OOM recovery

See [the recovery record](vm102-recovery.md). On servidor, run `bin/verify-vm102.sh` for
read-only checks of VM sizing, host headroom, all three nodes and guest kubelet health.
A failed check is a reason to investigate, not to restart the VM automatically.

## Hedgehog native Helm application

See [the deployment guide](hedgehog.md). `make hedgehog-up` installs the controller/API;
`make verify-hedgehog` checks readiness and admission; `make hedgehog-down` removes runtime
while preserving the API release and data. These commands use the adopted kubeconfig explicitly.
