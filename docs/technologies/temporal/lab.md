# Temporal: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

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
[the rollout tutorial](../go-rollout/lab.md) first. Create a fresh identity so a historical workflow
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
Clean up with the [direct withdrawal change](../go-rollout/lab.md) from the rollout tutorial; restoring the fabric does not erase
Temporal's historical result. Remove your scratch YAML afterward.
