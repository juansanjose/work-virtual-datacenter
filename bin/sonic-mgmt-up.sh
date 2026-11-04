#!/usr/bin/env bash
# Bring a containerlab SONiC node's management interface up, AFTER SONiC has
# finished booting.
#
# Why this exists as a separate step instead of a containerlab `exec`:
# containerlab runs `exec` commands right after the container starts, and SONiC's
# own boot then sets eth0 down again (the node has no MGMT_INTERFACE entry, so
# SONiC does not consider itself responsible for the link and leaves it down).
# Measured on this host: with the exec alone, the container shows the
# clab-assigned address on eth0, `docker exec ... ip -br addr` prints it, and the
# host still gets 100% packet loss. Raising the link after boot makes it
# reachable immediately and persistently.
#
# Idempotent: safe to run repeatedly. Prints what it observed, so the evidence
# shows whether the node actually needed the fix.
#
# Usage: bin/sonic-mgmt-up.sh [container-name] [wait-seconds]
set -uo pipefail

NAME="${1:-clab-vdc-sonic-sonic1}"
WAIT="${2:-300}"

echo "== waiting for SONiC control plane (up to ${WAIT}s) =="
for i in $(seq 1 "$((WAIT / 10))"); do
  if docker exec "$NAME" vtysh -c 'show version' >/dev/null 2>&1; then
    echo "  control plane answered after ~$((i * 10))s"; break
  fi
  sleep 10
done

# let SONiC finish the part of its boot that touches interfaces
for i in $(seq 1 30); do
  r=$(docker exec "$NAME" supervisorctl status 2>/dev/null | grep -c RUNNING)
  [ "${r:-0}" -ge 25 ] && break
  sleep 5
done
sleep 15

state=$(docker exec "$NAME" cat /sys/class/net/eth0/operstate 2>/dev/null)
echo "  eth0 operstate before: ${state:-unknown}"
docker exec "$NAME" ip link set eth0 up 2>&1
sleep 2
state=$(docker exec "$NAME" cat /sys/class/net/eth0/operstate 2>/dev/null)
ip=$(docker exec "$NAME" ip -4 -br addr show eth0 2>/dev/null | awk '{print $3}' | cut -d/ -f1)
echo "  eth0 operstate after:  ${state:-unknown}   address: ${ip:-none}"

if [ -n "$ip" ] && ping -c2 -W2 "$ip" >/dev/null 2>&1; then
  echo "  RESULT: reachable from this host at $ip"
  exit 0
fi
echo "  RESULT: still unreachable (see bin/verify-sonic-node.sh output)"
exit 1
