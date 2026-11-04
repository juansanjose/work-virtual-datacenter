# Rollout engine (Go)

`cmd/vdc` is the lab's own automation: it reads the fabric inventory, reports live
device state, and runs a staged change with verification and rollback. It exists
because the plan's first real milestone is "a reproducible network-change workflow
with canary verification, rollback, drift and crash recovery", and because a
change you cannot verify is a change you cannot safely roll back.

Everything here is exercised twice: against fakes in `go test ./...`, and against
the live netlab-owned SONiC fabric (`docs/evidence/fabric-a-rollout.txt`).

## Shape

```
cmd/vdc/                  CLI: fabric status | verify | rollout
internal/inventory/       loads inventory/fabric-a.yaml; the only source of device identity
internal/devices/         Device interface + SONiC driver (vtysh over docker exec)
internal/workflow/        the staged rollout engine and its assertions
changes/*.yaml            the changes themselves (what to configure, what to assert)
```

The engine never touches a CLI. It drives a `Device`, which is why the same logic
can be tested without hardware and then run against a real fabric unchanged.

## Stages

```
validate -> snapshot -> canary -> canary-verify -> staged -> final-verify -> done
                 \____________ rollback (restore + baseline verification) ____/
```

- **validate** rejects a change that names an unknown device, has a step with no
  commands, or has no assertions at all. Nothing is contacted: "a change with
  nothing to verify cannot be rolled back safely".
- **snapshot** captures every device the change will touch *before* anything is
  applied, so a rollback has a target.
- **canary** applies to one device first, with bounded retries.
- **canary-verify** is the gate: if the assertions do not hold, the rollout stops
  and no later stage runs. The evidence trail records that this happened.
- **staged** applies the remaining devices one at a time, re-verifying after each.
- **rollback** restores the snapshots in reverse order and then checks the
  change's `rollbackAssertions` (see below).

## Assertions are about effects, never about states

Two assertion kinds exist, and both are deliberately about what the fabric *did*:

| kind | meaning |
|---|---|
| `bgp-established` | the session with `peer` is Established **and has received at least one prefix**. An Established session that accepted nothing is reported as a failure, because that is exactly the FRR eBGP-policy trap this project hit twice |
| `bgp-rib-contains` | the device's received BGP table contains `prefix` |

Assertions can (and should) target a *different* device from the one being
configured: `changes/add-prefix.yaml` changes `s1` and asserts on `s2`, so a change
that configures cleanly but never propagates fails.

## `rollbackAssertions` is not `assertions`

`assertions` describe the goal that is abandoned when a rollout fails, so they are
NOT expected to hold after a rollback. `rollbackAssertions` describe the state that
must be true again once the rollback has run, e.g. both sessions Established.

This distinction is not academic: on this fabric BGP needed up to ~90 seconds after
a restore before the sessions came back. Without a baseline check the engine would
have reported "rolled back" while the network was still down.

## What running it measured (all of it is in the evidence file)

1. **`vtysh -f <file>` does not change the running configuration here.** Under
   SONiC 202511 + FRR 10.4.1 behind mgmtd it exits 0 and logs
   `[mgmtd] sending configuration` to every daemon, and the config is unchanged.
   A minimal experiment confirms it (evidence section 5). `Restore` therefore
   applies the snapshot as a `-c` configuration session, which does work.
2. **A restore must be verified, not assumed.** `Restore` re-reads the running
   configuration and compares it with the snapshot (as a set of significant
   lines). The first drill failed precisely here, loudly, instead of leaving a
   broken fabric behind with a success message.
3. **Verification needs a settle window.** A prefix announced on one node is not
   in the peer's RIB in the same instant, so the engine re-checks until the window
   expires (`--verify-window`, default 45s) instead of rolling back a change that
   is working.
4. **BGP re-establishment after a restore is slow** (tens of seconds, bounded by
   FRR's connect retry timer), which is why the rollback's baseline check needs
   real time and why a config-only rollback would look healthier than it is.

## Limits, stated rather than implied

- **Idempotency is per process.** The engine will not re-apply a change it already
  applied *in the same run*, which covers a retried event inside one workflow. A
  durable dedupe key that survives a process restart needs the persistence layer
  (Temporal + a state store), which is the next step; today a re-run of `vdc
  rollout` from a shell re-applies the change. The commands themselves are
  idempotent, so this is a correctness gap in *tracking*, not a compounding
  misconfiguration.
- **Management is `docker exec` + vtysh**, the path this fabric was verified with.
  The netlab-deployed containers do run sshd, so an SSH/Netmiko-style adapter is
  possible, but it has not been tested and is therefore not claimed.
- **One protocol.** Everything asserted here is BGP. There is no drift detection
  against intended state yet, and no telemetry/event pipeline (NATS/JetStream) in
  this path.

## Try it

```bash
make build                                   # bin/vdc
make test-go                                 # 19 unit tests
make vdc-status                              # live state, read from the inventory
make vdc-rollout                             # the happy path (canary + peer RIB assertion)
make vdc-drill                               # the failed canary: rollback + baseline check
```
