# Follow durable workflows and events

Run [the connection setup](00-start.md) first. Temporal records work that must survive process restarts.
Its worker performs device I/O. NATS JetStream stores observations and outcomes. The reaction worker hands
drift events to bounded remediation workflows and acknowledges them after handoff.

## Inspect without consuming work

```bash
systemctl is-active vdc-temporal vdc-worker vdc-nats
temporal workflow list --limit 10
nats --server 127.0.0.1:4222 stream info VDC_EVENTS
nats --server 127.0.0.1:4222 consumer report VDC_EVENTS
./bin/vdc drift check
./bin/vdc quarantine list
```

Workflow history and stream/consumer reports should be readable. A healthy service alone does not prove
that a particular change completed. Use the workflow ID printed by submit with
`temporal workflow show --workflow-id THE_PRINTED_ID`; replace the placeholder with the actual ID.
Do not start another `make worker` while the systemd worker already owns this lab's activities.

## Submit once and replay

This modifies Fabric A. Use the prefix absence checks and cleanup change from
[the rollout tutorial](05-network-automation.md) first. Create a fresh identity so a historical workflow
cannot satisfy a new exercise without applying anything:

```bash
python3 - <<'PY'
from pathlib import Path
from uuid import uuid4
import yaml
change = yaml.safe_load(Path('changes/add-prefix.yaml').read_text())
change['id'] = 'fabric-a/tutorial-' + uuid4().hex
Path('/tmp/vdc-tutorial-temporal.yaml').write_text(yaml.safe_dump(change, sort_keys=False))
PY
./bin/vdc submit --change /tmp/vdc-tutorial-temporal.yaml
./bin/vdc submit --change /tmp/vdc-tutorial-temporal.yaml
```

The first call waits for the result. The second should identify the existing workflow and return its
recorded outcome, without a second rollout. Check the peer's route and workflow history independently.
Clean up with the direct withdrawal change from the rollout tutorial; restoring the fabric does not erase
Temporal's historical result. Remove your scratch YAML afterward.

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

[Event contract](../events.md) · [Runbooks](../runbooks.md) · [Historical restart proof](../evidence/fabric-a-temporal.txt) · [Project index](README.md)
