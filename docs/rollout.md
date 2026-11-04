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

- **Idempotency is per process in `vdc rollout`** (the plain CLI path): it will not
  re-apply a change it already applied *in the same run*. A durable key that
  survives a process restart is provided by the Temporal path below, where the
  workflow ID *is* the change ID.
- **Management is `docker exec` + vtysh**, the path this fabric was verified with.
  The netlab-deployed containers do run sshd, so an SSH/Netmiko-style adapter is
  possible, but it has not been tested and is therefore not claimed.
- **One protocol.** Everything asserted here is BGP. There is no drift detection
  against intended state yet, and no telemetry/event pipeline (NATS/JetStream) in
  this path.

## Durable orchestration (Temporal)

The same engine runs as a Temporal workflow, which is what makes the rollout
survivable rather than merely repeatable.

```bash
bin/temporal-dev.sh          # dev server, FILE-BACKED SQLite on lab-ssd (/srv/vdc/temporal.db)
make worker                  # the worker owns the device drivers
make vdc-submit              # submit a change as a workflow
make temporal-history        # the recorded history
```

**What runs where.** Workflow code is orchestration only: deterministic, no file
access, no wall-clock sleeps, no device I/O. Every device interaction
(`Snapshot`, `Apply`, `Restore`, `Sessions`, `RIB`) is an activity in the worker
process. On replay, the workflow re-derives its decisions from recorded activity
results instead of re-running the change. The engine is shared unchanged: the
workflow injects `workflow.Now` as its clock and `workflow.Sleep` as its wait, and
a small adapter presents the workflow context as a `context.Context` (a Temporal
workflow context is deliberately not one).

**Durable idempotency.** The workflow ID is `vdc-rollout:<change ID>` with a
reject-duplicate policy, so a replayed submit (a retried webhook, a re-run after a
crash) returns the *earlier execution's outcome* instead of starting a second
rollout. Measured: the second `vdc submit` of the same change printed
`already has a workflow ...; not submitting again` and the original run ID.

**Survives a worker kill.** Measured end to end (`docs/evidence/fabric-a-temporal.txt`):
the drill workflow was submitted, its worker was killed ~30 s in, and the workflow
sat `Running` with no worker. A second worker picked up the *same* execution
(different WorkerID, using durable timers) and finished it: canary applied once,
verification failed, rollback restored the baseline, "the fabric is serviceable".

**Outcome-as-data.** A verification failure is returned inside the workflow result,
not as a workflow error, because the whole point is to report exactly what
happened; a failed workflow makes its payload awkward to retrieve. Validation
failures (the caller's mistake) *do* fail the workflow, so they are unmissable.

**Scope.** Single dev instance, SQLite, one node: the plan scopes Temporal to
development/testing, and nothing here is a production deployment claim. Activity
retry policy is deliberately `MaximumAttempts: 1` so that retries live in the
engine and every attempt appears in the evidence trail instead of being hidden by
Temporal. Signals and queries are not wired. The NATS/JetStream event path and drift
detection are (`docs/events.md`); this document is about the rollout itself. A change does
not have to be hand-written either: see "Changes generated from a rendered artifact" below.

## Try it

```bash
make build                                   # bin/vdc
make test-go                                 # the Go unit tests
make vdc-status                              # live state, read from the inventory
make vdc-rollout                             # the happy path (canary + peer RIB assertion)
make vdc-drill                               # the failed canary: rollback + baseline check
```

## Changes generated from a rendered artifact

A change does not have to be a hand-written command list. `vdc change-from-artifact` reads
the artifact manifest and writes the change for you:

```bash
make render                                    # inventory -> artifact (and intended state)
./bin/vdc change-from-artifact --manifest artifacts/fabric-a/manifest.json
./bin/vdc submit --change changes/rendered-<revision>.yaml
```

- **Steps** are the rendered configuration for each device, transformed into one vtysh
  configuration session by the same function the restore path uses, so "how to apply a
  configuration" has exactly one implementation.
- **Assertions** come from the inventory: every BGP session the device is supposed to have
  must be established again. The file is reviewable, so a reviewer adds whatever else the
  specific change needs.
- **Provenance** records the manifest, the input revision and a sha256 per device, verified
  at load time by both `rollout` and `submit`: an artifact edited after rendering, or a change
  generated from a different revision, exits 3 instead of deploying. The reviewed bytes are
  what gets applied, so a mismatch must stop the rollout rather than quietly apply whatever is
  on disk at the moment it runs.
- **Replay** is safe for free: the change ID is derived from the revision and the workflow ID
  from the change ID, so submitting the same change twice yields one execution and the second
  submission says `already has a workflow ...; not submitting again`.

A change pinned to an older revision is not deployable while the artifacts have moved on,
deliberately: regenerating from the current revision produces a new change ID, which is a new
deployment, which is what is wanted.

### Known limitation: applying is additive

Applying a configuration does not remove lines the device holds and the artifact does not.
Reverting the inventory converges the artifacts and the intended state, and the device keeps
the extra line: measured, deploying the reverted artifact reported `applied=true` while drift
still reported `unexpected: network 10.1.0.0/30`.

Until removals are computed from the snapshot the rollout already takes (with an explicit rule
for which lines are safe to negate, and assertions on the result), a removal is stated in a
hand-written change where a human can review it. `changes/withdraw-link-prefix.yaml` is
exactly that, and it converged the device back to the inventory.

## Evidence

- `docs/evidence/vdc-artifact-change.txt`: the whole cycle, raw, including both tamper
  refusals, the peer's BGP table gaining the prefix, the replay refusal, and the demonstration
  that deploying the reverted artifact does not remove the extra line.

## Not proven here

An artifact-generated change whose canary fails has not been exercised; the earlier canary
drill used a hand-written change. The rollback path is the same code, but that is an argument,
not evidence.
