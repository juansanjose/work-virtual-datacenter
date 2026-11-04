#!/usr/bin/env bash
# Assert a containerlab SONiC node is actually operational, and record what it
# does NOT provide.
#
# What this checks (each has failed independently elsewhere):
#   1. container running
#   2. management interface has the containerlab-assigned address
#   3. SONiC's own CLI answers (`show version` inside the container)
#   4. FRR inside SONiC answers over vtysh (the control plane netlab will drive)
#   5. the config DB has the front-panel port (Ethernet0 / eth1)
#   6. sshd is NOT listening -> the container path is docker-exec-only, which is
#      the fact that decides whether a Netmiko-style rollout applies to this
#      device at all
#
# Usage: bin/verify-sonic-node.sh [container-name] [wait-seconds]
set -uo pipefail

NAME="${1:-clab-vdc-sonic-sonic1}"
WAIT="${2:-240}"
fail=0

check() { if grep -q -- "$3" <<<"$2"; then echo "  PASS  $1"; else echo "  FAIL  $1 (missing: $3)"; fail=1; fi }

echo "== waiting up to ${WAIT}s for SONiC to finish booting =="
for i in $(seq 1 "$((WAIT / 10))"); do
  if docker exec "$NAME" vtysh -c 'show version' >/dev/null 2>&1; then echo "  vtysh answered after ~$((i * 10))s"; break; fi
  sleep 10
done

echo "== 1. container =="
state=$(docker inspect -f '{{.State.Status}}' "$NAME" 2>/dev/null || echo absent)
echo "  state: $state"
[ "$state" = "running" ] || fail=1

echo "== 2. management interface =="
mgmt=$(docker exec "$NAME" ip -br addr show eth0 2>/dev/null)
echo "  $mgmt"
check "eth0 has a containerlab address" "$mgmt" "172.31.31."

echo "== 3. SONiC CLI =="
ver=$(docker exec "$NAME" show version 2>&1 | head -12)
echo "$ver" | sed 's/^/  /'
check "SONiC 'show version' returns a version" "$ver" "SONiC"

echo "== 4. control plane (FRR inside SONiC) =="
vt=$(docker exec "$NAME" vtysh -c 'show version' 2>&1 | head -3)
check "vtysh answers" "$vt" "FRR"

echo "== 5. front-panel port =="
ifs=$(docker exec "$NAME" show interface status 2>&1)
check "Ethernet0 present in interface status" "$ifs" "Ethernet0"

echo "== 6. sshd (expected ABSENT on the container) =="
ssh=$(docker exec "$NAME" ss -ltn 2>/dev/null | grep -c ':22 ')
if [ "${ssh:-0}" -eq 0 ]; then
  echo "  NOTE  no sshd listener: this device is reachable via 'docker exec' only."
  echo "        Configuration-over-SSH (Netmiko/gNMI rollout) is NOT proven by this profile."
else
  echo "  NOTE  sshd IS listening on :22 -- re-check before assuming docker-exec-only."
fi

echo
if [ "$fail" -eq 0 ]; then echo "RESULT: PASS"; else echo "RESULT: FAIL"; fi
exit "$fail"
