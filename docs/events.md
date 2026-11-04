# Durable events (NATS JetStream)

The plan requires durable health and drift events: "publish ... normalized health
events into file-backed NATS JetStream streams with durable consumers. Define event
IDs, deduplication, retention, explicit acknowledgements and replay behavior.
Acknowledge only after durable workflow handoff; make redelivery idempotent and
reconcile missed state. Core NATS alone does not provide the promised
persistence/replay behavior."

That is exactly why this is JetStream and not core NATS: core NATS drops a message
when no subscriber is connected and cannot replay. Measured behaviour of what is
running now is in `docs/evidence/vdc-services-and-events.txt`.

## What runs

| Piece | Where | Notes |
|---|---|---|
| `vdc-nats.service` | `/usr/local/bin/nats-server` with `platform/nats/nats.conf` | JetStream, **file** storage, `store_dir: /srv/vdc/nats` (the `lab-ssd` zfspool dataset) |
| `vdc-temporal.service` | `bin/temporal-dev.sh` | file-backed SQLite at `/srv/vdc/temporal.db` |
| `vdc-worker.service` | `bin/vdc worker` | owns the device drivers; the only process that touches the fabric |

Install or refresh them with `bin/install-lab-services.sh` (units are kept in
`platform/systemd/`, so what is running is what is in git).

## Subject and stream contract

```
stream  VDC_EVENTS     subjects: vdc.>     storage: file     max-age: 168h
        dedupe window: 2m  (keyed on the Nats-Msg-Id header)
consumer vdc-worker     pull, deliver-all, explicit ack, max-deliver 5
```

| Subject | Meaning |
|---|---|
| `vdc.rollout.completed` | a change finished; payload carries the change ID, outcome and workflow ID |
| `vdc.drift.detected` | running state diverged from intended outside a rollout |
| `vdc.health.*` | device health observations feeding the lifecycle state machine |

Rules that the implementation must keep, because they are what make the
persistence worth having:

1. **Every event carries a stable ID** in `Nats-Msg-Id`, derived from the thing it
   describes (change ID + stage, or device + observation), never from a timestamp
   or a random number. That is what makes the stream deduplicate a replayed event.
2. **Acknowledge after the durable handoff, not before.** The consumer acks once
   the workflow that owns the reaction has accepted the event (i.e. the Temporal
   workflow is started, and its ID is the idempotency key). An event acked before
   the handoff is a change that never happens and is never retried.
3. **Redelivery is expected, so handlers must be idempotent.** Measured: an
   unacknowledged event is redelivered with `tries: 2` after the ack window.
   Handlers therefore key on the event ID and on the workflow ID, both of which
   the platform already deduplicates.
4. **Retention is a lab-shaped 7 days** in the stream config, so a stopped consumer
   can catch up over a night but a runaway publisher cannot fill the pool.

## Verified now (see the evidence file)

- two publishes of the same event with the same `Nats-Msg-Id` -> **one** message;
- the message survives a `vdc-nats` restart (file storage on the Proxmox pool);
- a durable pull consumer with explicit ack: acking removes it, not acking gets it
  redelivered with `tries: 2`.

## Wired now (Go, in this repository)

| Piece | What it does |
|---|---|
| `internal/events` | `Event` + stable `MessageID`, `Publish`, and a durable consumer whose ack policy lives in `HandleOne` (success -> AckSync, handler failure -> Nak, unparseable or id-less -> Ack **and report** so a poison message cannot loop) |
| `internal/drift` | intended state on the Proxmox pool (`/srv/vdc/intended`), `Differences` using the *same* significance rule as the restore verification |
| `vdc events tail` | explicit-ack durable consumer, `--durable` names the consumer |
| `vdc drift capture` / `vdc drift check [--publish]` | record intended state; compare and optionally publish `vdc.drift.detected` per drifted device |
| `vdc react` | the reaction worker: consumes `vdc.drift.detected`, starts a bounded remediation workflow, and **acks only after the workflow start succeeded** |
| `internal/temporalwf/react.go` | `RemediateDriftWorkflow`: re-measures, repairs by restoring intended state, bounded attempts with a cooldown, quarantine on exhaustion |
| `vdc quarantine list` / `clear` | who is out of automatic remediation, and the operator's return-to-service action |
| worker activity `PublishEvent` | finished rollouts publish `vdc.rollout.completed`, exhausted remediation publishes `vdc.device.quarantined` |

Measured in `docs/evidence/vdc-events-agent.txt`: a change made behind the
tooling's back was detected (2 differing lines), published under dedupe key
`drift:s1:<hash of the differences>`, consumed, acked, and **not replayed** on a
second consume while a durable consumer exists server-side. A rollout submitted as
a workflow published its own `rollout.completed` event with change, outcome,
workflow ID and run ID.

Two bugs this exposed in the consumer itself, both fixed:

1. `defer sub.Unsubscribe()` removed the durable pull consumer, so every run
   recreated one and delivered from the beginning of the stream. That looks exactly
   like a broken acknowledgement, and it is why the durable is now left in place.
2. Hand-published CLI-format events (no `id`) are poison by the rules above: acked
   so they cannot loop, reported so they are not silent.

Two more, found by running the reaction worker rather than reasoning about it:

3. The handler waited for the workflow's *result* inside the ack path. A healthy but
   slow remediation (device down, workflow sleeping between attempts) then exceeded
   the consumer's context and the event was nacked even though the handoff had
   succeeded. The rule is ack-on-handoff, and it cost a real redelivery to notice.
4. With `REJECT_DUPLICATE` the SDK returned a handle to the **first** execution
   instead of an "already started" error, so the duplicate was correctly not run but
   the code printed "started ...". The reaction worker now asks
   `DescribeWorkflowExecution` explicitly and says what it found.

## Reactions: bounded, idempotent remediation

`vdc react` is the reaction half of this contract. For each drift event it starts
`RemediateDriftWorkflow` under an ID derived from the event's own dedupe key, and
acknowledges only after that start succeeded: losing a reaction is worse than
handling one twice, and handling one twice is prevented by the ID.

The workflow itself carries the three properties the plan asks for:

- **Bounded.** At most `--max-attempts` (default 3) repair attempts with a cooldown
  between them. On exhaustion it writes `/srv/vdc/quarantine/<device>.json` with the
  reason and publishes `vdc.device.quarantined`. No endless loop.
- **Quarantined means not retried.** A later event for a quarantined device is still
  acknowledged (the queue must not stall on it) but the workflow returns
  `quarantined` with zero attempts and the recorded reason. `vdc quarantine clear
  --device X` is the operator's explicit return to service.
- **Ordering-honest.** It re-measures the drift before repairing, so a late event for
  drift that is already gone reports `already-clean` rather than restoring over
  something that was fine.

Three independent dedupe layers, all measured
(`docs/evidence/vdc-reaction-remediation.txt`):

| Layer | What it stops |
|---|---|
| Stream `Nats-Msg-Id` | a republished event becoming a second stream message at all |
| Workflow ID + explicit existence check | a second stream message for the same observation starting a second remediation |
| Quarantine marker | repeated remediation of a device that keeps failing |

### The gap between the last two layers, and the way through it

Measured 2026-11-04. The two rules are each correct and combine badly:

- the dedupe key is derived from the observation, so a periodic check that keeps seeing
  the same drift publishes one event rather than one per run (by design);
- a device that fails remediation is quarantined, and the remedy is for a human to fix
  the cause and clear the quarantine.

After that clear the device is still drifting **identically**, so the event is
deduplicated against the one that already failed and the automatic path cannot restart the
remediation at all. Nothing is broken and nothing loops, but the device stays drifted and
no event will say so again.

`vdc remediate --device X` is the way through: it takes the drift as it is now and starts
the same workflow under an ID that is not derived from the observation, because a manual
action is not an observation. `vdc quarantine clear` prints that command. An automatic
alternative (a time-bucketed key, or including the quarantine generation in the key) would
have to give up either the "one event per standing drift" property or the stability of the
key, so the explicit path is the honest trade.

## What is still not done

- **Remediation is automatic, but its repair set is one action.** It restores the captured
  intended configuration. Anything that needs a different fix (a reload, a reboot, a rollback to
  an older revision) is not in the workflow. The restore reconciles rather than only adding:
  configuration the intended state does not account for is taken away, so a device that drifted
  by gaining a line converges as well as one whose value changed.
- **One remediation per observation, not per device.** Two *different* observations
  of the same device can run concurrently; the quarantine marker is what bounds a
  device that keeps failing.
- **Auth and TLS.** The server is bound to loopback with no credentials: a lab
  service, explicitly not a production deployment.
- **One server, no clustering.** A single NATS instance is a single point of failure
  by construction, and so is the single Temporal dev server.
