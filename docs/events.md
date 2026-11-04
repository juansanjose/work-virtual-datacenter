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

## Not wired yet

The Go side: `internal/events` (publish on rollout completion, consume with
explicit ack after the workflow handoff) and the drift detector that publishes
`vdc.drift.detected` by comparing running state with intended state. Until that
lands, the stream and consumer above are exercised with the `nats` CLI, not by the
agent's own code, and this document says so rather than implying otherwise.
