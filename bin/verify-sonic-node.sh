#!/usr/bin/env bash
# Assert a containerlab SONiC (kind: sonic-vs) node is actually operational, and
# record what it does NOT provide.
#
# Deliberate design: the *version* fact is read from the file the build writes
# itself (/etc/sonic/sonic_version.yml), NOT from the `show version` CLI, because
# on this build (branch 202511) `show version` crashes with
#     KeyError: 'debian_version'  in  /usr/local/lib/python3.11/.../show/main.py
# Asserting on that CLI would report a healthy device as broken; not checking at
# all would hide a real upstream defect. So the defect is printed as a KNOWN line
# and the device facts are asserted directly against the databases and daemons.
#
# Usage: bin/verify-sonic-node.sh [container-name] [wait-seconds]
set -uo pipefail

NAME="${1:-clab-vdc-sonic-sonic1}"
WAIT="${2:-300}"
fail=0

check() { if grep -q -- "$3" <<<"$2"; then echo "  PASS  $1"; else echo "  FAIL  $1 (missing: $3)"; fail=1; fi }

echo "== waiting up to ${WAIT}s for SONiC to finish starting =="
# Readiness is NOT "CONFIG_DB answers": the databases come up roughly 30s in,
# while bgpd/orchagent and friends are still starting -- checking at that moment
# reports a healthy node as broken. Wait for the control plane plus the daemon
# set instead.
for i in $(seq 1 "$((WAIT / 10))"); do
  v=$(docker exec "$NAME" vtysh -c 'show version' 2>/dev/null | head -1)
  r=$(docker exec "$NAME" supervisorctl status 2>/dev/null | grep -c RUNNING)
  if grep -q FRR <<<"$v" && [ "${r:-0}" -ge 25 ]; then
    echo "  ready after ~$((i * 10))s (daemons RUNNING: $r)"; break
  fi
  sleep 10
done

echo "== 1. container =="
state=$(docker inspect -f '{{.State.Status}}' "$NAME" 2>/dev/null || echo absent)
echo "  state: $state"
[ "$state" = "running" ] || fail=1

echo "== 2. management reachability (measured from this host, not assumed) =="
mgmtip=$(docker exec "$NAME" ip -4 -br addr show eth0 2>/dev/null | awk '{print $3}' | cut -d/ -f1)
echo "  eth0 address: ${mgmtip:-none}"
if [ -n "$mgmtip" ] && ping -c1 -W2 "$mgmtip" >/dev/null 2>&1; then
  echo "  PASS  host can reach the node at $mgmtip"
else
  echo "  FAIL  host cannot reach the node's management address"
  echo "        usual cause on this kind: eth0 is left administratively down and"
  echo "        SONiC never raises it (no MGMT_INTERFACE in CONFIG_DB). Fix:"
  echo "          docker exec $NAME ip link set eth0 up"
  echo "        the topology file carries this as an exec command for new deploys."
  fail=1
fi

echo "== 3. build identity (from the build's own file, not the CLI) =="
yml=$(docker exec "$NAME" cat /etc/sonic/sonic_version.yml 2>&1 | head -14)
echo "$yml" | sed 's/^/  /'
branch=$(grep -E '^branch:' <<<"$yml" | tr -d "'" | awk '{print $2}')
check "asic_type is vs" "$yml" "asic_type: vs"
check "a branch is recorded" "$yml" "branch:"

echo "== 4. databases =="
cfg=$(docker exec "$NAME" sonic-db-cli CONFIG_DB ping 2>&1 | head -1)
app=$(docker exec "$NAME" sonic-db-cli APPL_DB ping 2>&1 | head -1)
echo "  CONFIG_DB: $cfg"
echo "  APPL_DB:   $app"
check "CONFIG_DB reachable" "$cfg" "True"
check "APPL_DB reachable" "$app" "True"

echo "== 5. supervisord daemons =="
sup=$(docker exec "$NAME" supervisorctl status 2>&1)
running=$(grep -c RUNNING <<<"$sup")
echo "  RUNNING: $running  (STOPPED entries are expected until BGP/interface config exists)"
grep STOPPED <<<"$sup" | awk '{print "    stopped: "$1}' | head -8
[ "${running:-0}" -ge 10 ] || { echo "  FAIL  too few SONiC daemons running"; fail=1; }

echo "== 6. control plane (FRR inside SONiC) =="
vt=$(docker exec "$NAME" vtysh -c 'show version' 2>&1 | head -4)
check "vtysh answers" "$vt" "FRR"

echo "== 7. front-panel ports =="
ifs=$(docker exec "$NAME" show interface status 2>&1)
check "Ethernet0 present in interface status" "$ifs" "Ethernet0"
echo "  ports listed: $(grep -c 'Ethernet' <<<"$ifs")"

echo "== 8. sshd (expected ABSENT on the container) =="
ssh=$(docker exec "$NAME" ss -ltn 2>/dev/null | grep -c ':22 ')
if [ "${ssh:-0}" -eq 0 ]; then
  echo "  NOTE  no sshd listener: this node is reachable via 'docker exec' only."
  echo "        netlab drives SONiC containers the same way, so a Netmiko/gNMI"
  echo "        rollout path is NOT proven by this profile."
else
  echo "  NOTE  sshd IS listening on :22 -- re-check before assuming docker-exec-only."
fi

echo "== 9. known upstream defect on this build (not counted as our failure) =="
if docker exec "$NAME" bash -lc 'show version' >/dev/null 2>&1; then
  echo "  NOTE  'show version' works on branch ${branch:-unknown}"
else
  err=$(docker exec "$NAME" bash -lc 'show version' 2>&1 | grep -E 'KeyError|Error|not found' | tail -1)
  echo "  KNOWN 'show version' exits non-zero on branch ${branch:-unknown}"
  echo "        error: ${err:-<no error line captured>}"
  echo "        the version fact is therefore read from /etc/sonic/sonic_version.yml"
fi

echo
if [ "$fail" -eq 0 ]; then echo "RESULT: PASS"; else echo "RESULT: FAIL"; fi
exit "$fail"
