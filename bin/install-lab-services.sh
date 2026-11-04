#!/usr/bin/env bash
# Install and start the lab's standing services under systemd.
#
# Why systemd rather than a background shell, which is what happened first:
# measured on this host, a Temporal server and a worker started from a session were
# gone nine hours later (the shell that owned them had exited), while the lab
# itself -- the containerlab fabric -- was still running fine. A standing lab needs
# services that outlive the shell and come back after a reboot.
#
# The units reference configuration kept in this repository, and every one of them
# writes its state to the Proxmox storage pool (/srv/vdc, dataset
# lab-ssd/vdc-state), so nothing important lives in a session or in /tmp.
#
# usage: bin/install-lab-services.sh [--no-start]
set -euo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
STATE=/srv/vdc
UNITS=(vdc-nats vdc-temporal vdc-worker)
START=1
[ "${1:-}" = "--no-start" ] && START=0

echo "== preflight =="
command -v nats-server >/dev/null || { echo "nats-server missing (see versions.yaml)"; exit 1; }
command -v temporal >/dev/null || { echo "temporal CLI missing (see versions.yaml)"; exit 1; }
if [ ! -x "$REPO/bin/vdc" ]; then
  echo "  bin/vdc not built; running 'make build'"
  (cd "$REPO" && make build >/dev/null)
fi
[ -d "$STATE" ] || { echo "$STATE missing: zfs create -o mountpoint=$STATE lab-ssd/vdc-state"; exit 1; }
echo "  nats-server $(nats-server --version | awk '{print $2}')"
echo "  temporal     $(temporal --version 2>&1 | awk '{print $3, $4}')"
echo "  state dir    $STATE"

echo "== installing units from $REPO/platform/systemd =="
for u in "${UNITS[@]}"; do
  install -m 0644 "$REPO/platform/systemd/$u.service" "/etc/systemd/system/$u.service"
  echo "  installed $u.service"
done
systemctl daemon-reload

if [ "$START" -eq 1 ]; then
  echo "== enabling and starting (dependency order: nats, temporal, worker) =="
  systemctl enable --now vdc-nats.service
  systemctl enable --now vdc-temporal.service
  systemctl enable --now vdc-worker.service
  sleep 6
  echo
  systemctl --no-pager --lines=0 status "${UNITS[@]/%/.service}" || true
  echo "== health =="
  curl -fsS http://127.0.0.1:8222/healthz >/dev/null && echo "  nats:      healthy (jetstream store $(du -sh "$STATE/nats" 2>/dev/null | cut -f1))" || echo "  nats:      NOT HEALTHY"
  temporal operator cluster health 2>/dev/null | head -1 | sed 's/^/  temporal:  /'
  systemctl is-active vdc-worker.service | sed 's/^/  worker:    /'
fi
