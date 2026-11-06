# NATS JetStream: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

## Observe events

```bash
./bin/vdc events tail --durable tutorial-audit --idle-timeout 15s
```

This creates/uses a durable consumer and acknowledges messages it prints. It changes consumer state;
use your own durable name, not the remediation consumer's name. A second tail with that name should not
print already acknowledged events. An idle timeout with no events is not a delivery failure.


## Respond to drift

First decide whether a difference is intended. `drift capture` changes the baseline; it is not a repair.
For an unintended difference, the manual path is:

```bash
./bin/vdc remediate --device s1
./bin/vdc drift check
./bin/vdc quarantine list
```

This can remove device configuration not in `/srv/vdc/intended/s1.conf`; use it only when that baseline
is the desired state. A clean device can report `already-clean`. A failure after bounded attempts can
quarantine it. Fix the cause before `vdc quarantine clear --device s1`; clearing alone cannot restart an
identical deduplicated observation, so use explicit remediation afterward if drift remains.

The event-driven path is `vdc drift check --publish`, followed by `vdc react --idle-timeout 30s`.
Publishing writes to NATS and react can repair devices for pending events, not only the newest event.
Inspect the stream/backlog and intended state before using it. Read the resulting workflow, then recheck
drift and BGP. No automatic remediation loop is established by merely running a drift check.

[Event contract](../../events.md) · [Runbooks](../../runbooks.md) · [Historical restart proof](../../evidence/fabric-a-temporal.txt) · [Project index](../README.md)


After the observation exercise, remove only its consumer: `nats --server 127.0.0.1:4222 consumer rm VDC_EVENTS tutorial-audit --force`. This discards that consumer’s delivery position, not the stream.
