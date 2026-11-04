#!/usr/bin/env bash
# Assert the netlab-defined Fabric A (two SONiC nodes, eBGP) actually exchanges
# routes. This is the plan's Phase 2 acceptance check against the fabric that
# netlab owns, not against a hand-built topology.
#
# Why not `netlab validate`: netlab reports SONiC as *minimal* support, and its
# validation plugins are device-template driven. If `netlab validate` has no
# sonic template for a test, that must be reported as unsupported rather than
# read as a pass, so the assertions are made directly against the device's own
# control plane here, and `netlab validate` is tried separately.
#
# The assertions are deliberately about effects, not states:
#   session Established AND the peer's prefix present in the received RIB AND the
#   peer loopback reachable over the data plane. On this project an Established
#   session with an empty RIB has already been observed twice.
#
# Usage: bin/verify-netlab-sonic-bgp.sh [topology-name] [wait-seconds]
set -uo pipefail

TOPO="${1:-netlab}"
PREFIX="clab-${TOPO}"
WAIT="${2:-420}"
fail=0

vtysh() { docker exec "${PREFIX}-$1" vtysh -c "$2" 2>/dev/null; }
check() { if grep -q -- "$3" <<<"$2"; then echo "  PASS  $1"; else echo "  FAIL  $1 (missing: $3)"; fail=1; fi }

echo "== waiting up to ${WAIT}s for both nodes to be ready =="
for i in $(seq 1 "$((WAIT / 15))"); do
  ok=0
  for n in s1 s2; do
    v=$(docker exec "${PREFIX}-${n}" vtysh -c 'show version' 2>/dev/null | head -1)
    # Readiness is "the daemon that carries BGP is running", not a raw process count. This image
    # reports 23 RUNNING + 4 EXITED + 7 STOPPED; an earlier version of this script required 25
    # RUNNING, so the gate could never pass and the drill waited its full timeout while BGP was
    # already Established. Count bgpd specifically, and keep a loose sanity floor.
    bgpd=$(docker exec "${PREFIX}-${n}" supervisorctl status bgpd 2>/dev/null)
    r=$(docker exec "${PREFIX}-${n}" supervisorctl status 2>/dev/null | grep -c RUNNING)
    grep -q FRR <<<"$v" && grep -q RUNNING <<<"$bgpd" && [ "${r:-0}" -ge 20 ] && ok=$((ok + 1))
  done
  if [ "$ok" -eq 2 ]; then echo "  both nodes ready after ~$((i * 15))s"; break; fi
  sleep 15
done

echo "== containers =="
for n in s1 s2; do
  st=$(docker inspect -f '{{.State.Status}}' "${PREFIX}-${n}" 2>/dev/null || echo absent)
  printf '  %-3s %s\n' "$n" "$st"
  [ "$st" = "running" ] || fail=1
done

echo "== sshd on the node (netlab bootstraps it into docker-sonic-vs) =="
for n in s1 s2; do
  if docker exec "${PREFIX}-${n}" ss -ltn 2>/dev/null | grep -q ':22 '; then
    echo "  NOTE  $n has sshd listening: a ssh-based collection path may be possible here,"
    echo "        unlike the raw containerlab deploy, where no sshd was present"
  else
    echo "  NOTE  $n has no sshd listener (netlab drives this device with docker exec)"
  fi
done

echo "== eBGP sessions =="
sess1=$(vtysh s1 'show bgp neighbor 10.1.0.2')
sess2=$(vtysh s2 'show bgp neighbor 10.1.0.1')
check "s1 session to 10.1.0.2 Established" "$sess1" "BGP state = Established"
check "s2 session to 10.1.0.1 Established" "$sess2" "BGP state = Established"

echo "== received RIB (what the fabric actually learned) =="
rib1=$(vtysh s1 'show bgp ipv4 unicast')
rib2=$(vtysh s2 'show bgp ipv4 unicast')
check "s1 learned s2's loopback 10.0.0.2/32" "$rib1" "10.0.0.2/32"
check "s2 learned s1's loopback 10.0.0.1/32" "$rib2" "10.0.0.1/32"
sum1=$(grep -oE 'Displayed [0-9]+ routes and [0-9]+ total paths' <<<"$rib1")
sum2=$(grep -oE 'Displayed [0-9]+ routes and [0-9]+ total paths' <<<"$rib2")
echo "  s1: ${sum1:-<no summary>}"
echo "  s2: ${sum2:-<no summary>}"
for s in "$sum1" "$sum2"; do
  r=$(grep -oE 'Displayed [0-9]+' <<<"$s" | grep -oE '[0-9]+')
  [ "${r:-0}" -ge 1 ] || { echo "  FAIL  a received RIB has no routes"; fail=1; }
done

echo "== data plane: peer loopback reachable (this is the datapath proof) =="
for pair in "s1 10.0.0.2" "s2 10.0.0.1"; do
  set -- $pair
  if docker exec "${PREFIX}-$1" ping -c2 -W2 "$2" >/dev/null 2>&1; then
    echo "  PASS  $1 can reach $2"
  else
    echo "  FAIL  $1 cannot reach $2 over the fabric data plane"; fail=1
  fi
done

echo "== eBGP policy marker (the trap this project hit twice) =="
for n in s1 s2; do
  if grep -q 'ebgp-requires-policy' <(vtysh "$n" 'show running-config'); then
    echo "  PASS  $n has 'no bgp ebgp-requires-policy' in the running config"
  else
    echo "  WARN  $n has no 'no bgp ebgp-requires-policy': inbound updates may be"
    echo "        discarded while the session still reads Established (check PfxRcd)"
  fi
done

echo
if [ "$fail" -eq 0 ]; then echo "RESULT: PASS"; else echo "RESULT: FAIL"; fi
exit "$fail"
