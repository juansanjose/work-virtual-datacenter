#!/usr/bin/env bash
# Start the lab's Temporal development server with FILE-BACKED SQLite persistence.
#
# Why not the default in-memory mode: the plan requires that workflow history
# survive a restart of the workflow service and of a worker. An in-memory dev
# server cannot show that, and the whole point of this component is durable
# orchestration (a replayed event must not re-apply a change).
#
# Why this path: the database lives on the Proxmox storage pool (lab-ssd zfspool,
# mounted at /srv/vdc) rather than under /root, so it is snapshotted and backed up
# with the rest of the lab. That dataset is created by:
#     zfs create -o mountpoint=/srv/vdc lab-ssd/vdc-state
#
# Single instance, single node, SQLite: this is a development/lab service, which is
# exactly the scope the plan sets for Temporal ("SQLite is supported for
# development and testing only"). No production claim is made here.
set -euo pipefail

DB="${VDC_TEMPORAL_DB:-/srv/vdc/temporal.db}"
ADDR="${VDC_TEMPORAL_ADDR:-127.0.0.1}"
PORT="${VDC_TEMPORAL_PORT:-7233}"
UI_PORT="${VDC_TEMPORAL_UI_PORT:-8233}"
NAMESPACE="${VDC_TEMPORAL_NAMESPACE:-default}"

[ -d "$(dirname "$DB")" ] || {
  echo "state directory $(dirname "$DB") does not exist." >&2
  echo "create it first: zfs create -o mountpoint=$(dirname "$DB") lab-ssd/vdc-state" >&2
  exit 1
}
command -v temporal >/dev/null || { echo "temporal CLI not installed (see versions.yaml)" >&2; exit 1; }

echo "temporal dev server"
echo "  db         $DB"
echo "  frontend   $ADDR:$PORT"
echo "  ui         http://$ADDR:$UI_PORT"
echo "  namespace  $NAMESPACE"
echo "stop with Ctrl-C; the database file is what survives, not this process"
exec temporal server start-dev \
  --db-filename "$DB" \
  --ip "$ADDR" \
  --port "$PORT" \
  --ui-port "$UI_PORT" \
  --namespace "$NAMESPACE" \
  --log-level warn
