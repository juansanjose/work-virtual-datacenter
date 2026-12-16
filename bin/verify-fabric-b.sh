#!/usr/bin/env bash
# Fabric B acceptance, the plan's line 196: expected BGP peers establish, advertised routes match the
# inventory, cross-leaf traffic succeeds, a link failure produces observable recovery, and restoring the
# link restores reachability.
#
#   bin/verify-fabric-b.sh
#
# Each of the four leaves peers with both spines.
#
# The link-failure check brings down leaf1's uplink to spine2 and requires the cross-leaf datapath to
# survive on the other spine. A fabric that only proves "sessions were up once" is not the thing the
# plan asks for.
set -uo pipefail

case "${1:-}" in
  "") read_only=false ;;
  --read-only) read_only=true ;;
  *) printf 'Usage: %s [--read-only]\n' "$0" >&2; exit 2 ;;
esac

PREFIX=clab-fabricb
PASS=0
FAIL=0

pass() { printf '  PASS  %s\n' "$*"; PASS=$((PASS + 1)); }
fail() { printf '  FAIL  %s\n' "$*"; FAIL=$((FAIL + 1)); }

vy() { docker exec "${PREFIX}-$1" vtysh -c "$2" 2>/dev/null; }
sh_() { docker exec "${PREFIX}-$1" sh -c "$2" 2>/dev/null; }

# expected sessions, from the inventory's addressing
declare -A SESSIONS=(
  [leaf1]="10.21.1.1 10.21.3.1"
  [leaf2]="10.21.2.1 10.21.4.1"
  [leaf3]="10.21.5.1 10.21.7.1"
  [leaf4]="10.21.6.1 10.21.8.1"
  [spine1]="10.21.1.2 10.21.2.2 10.21.5.2 10.21.6.2"
  [spine2]="10.21.3.2 10.21.4.2 10.21.7.2 10.21.8.2"
)
declare -A REMOTE_LOOPS=(
  [leaf1]="10.20.0.11/32 10.20.0.12/32 10.20.0.22/32 10.20.0.23/32 10.20.0.24/32"
  [leaf2]="10.20.0.11/32 10.20.0.12/32 10.20.0.21/32 10.20.0.23/32 10.20.0.24/32"
  [leaf3]="10.20.0.11/32 10.20.0.12/32 10.20.0.21/32 10.20.0.22/32 10.20.0.24/32"
  [leaf4]="10.20.0.11/32 10.20.0.12/32 10.20.0.21/32 10.20.0.22/32 10.20.0.23/32"
  [spine1]="10.20.0.21/32 10.20.0.22/32 10.20.0.23/32 10.20.0.24/32"
  [spine2]="10.20.0.21/32 10.20.0.22/32 10.20.0.23/32 10.20.0.24/32"
)
NODES="spine1 spine2 leaf1 leaf2 leaf3 leaf4"

echo "== 1. the six nodes are running =="
for n in $NODES; do
  state=$(docker inspect -f '{{.State.Status}}' "${PREFIX}-$n" 2>/dev/null)
  [ "$state" = "running" ] && pass "$n is running" || fail "$n is not running (state: ${state:-missing})"
done

echo "== 2. every node has a live bgpd =="
for n in $NODES; do
  daemons=$(sh_ "$n" 'pgrep -fc "frr/bgpd" || true')
  [ "${daemons:-0}" -ge 1 ] && pass "$n bgpd is running" || fail "$n has no bgpd process"
done

echo "== 3. every expected eBGP session is Established =="
# Poll: a session that has just come up can be one probe away from Established, and failing on that
# would report a flaky fabric that is not flaky.
established() {
  local node=$1 peer=$2
  for _ in $(seq 1 15); do
    vy "$node" "show bgp neighbors $peer" | grep -q "BGP state = Established" && return 0
    sleep 2
  done
  return 1
}
for n in $NODES; do
  for peer in ${SESSIONS[$n]}; do
    if established "$n" "$peer"; then
      pass "$n <-> $peer Established"
    else
      fail "$n <-> $peer is not Established"
      vy "$n" "show bgp neighbors $peer" | grep -E "BGP state|Last reset" | head -2 | sed 's/^/        /'
    fi
  done
done

echo "== 4. required loopbacks are present in BGP =="
for n in $NODES; do
  rib=$(vy "$n" "show ip bgp")
  for prefix in ${REMOTE_LOOPS[$n]}; do
    if printf '%s' "$rib" | grep -Fq "$prefix"; then
      pass "$n learned $prefix"
    else
      fail "$n did not learn $prefix"
    fi
  done
  echo "        $n: $(printf '%s' "$rib" | grep -E '^Displayed|total paths' | head -1)"
done

echo "== 5. the policy marker that has bitten this project twice =="
for n in $NODES; do
  if vy "$n" 'show running-config' | grep -q "no bgp ebgp-requires-policy"; then
    pass "$n has 'no bgp ebgp-requires-policy'"
  else
    fail "$n lacks 'no bgp ebgp-requires-policy' (sessions establish but updates are dropped silently)"
  fi
done

echo "== 6. cross-leaf traffic on the data plane =="
# Sourced from leaf1's loopback, because that is the only address end-to-end routable in this design:
# the underlay's /30s are not advertised (leaf2 answers "Network not in table" for 10.21.1.0/30), so an
# unsourced ping leaves from the link address and has no return path. Loopback-to-loopback is the
# standard fabric reachability test, and it is what the plan means by cross-leaf traffic.
for source in {1..4}; do
  for destination in {1..4}; do
    [[ $source != "$destination" ]] || continue
    if sh_ "leaf$source" "ping -I 10.20.0.2$source -c 2 -W 2 10.20.0.2$destination" | grep -q ' 0% packet loss'; then
      pass "leaf$source reaches leaf$destination"
    else
      fail "leaf$source cannot reach leaf$destination"
    fi
  done
done

if "$read_only" || [[ $FAIL -gt 0 ]]; then
  printf '\nfabric B: %s passed, %s failed\n' "$PASS" "$FAIL"
  [[ $FAIL -eq 0 ]]
  exit $?
fi

# Restore the uplink even if the failure drill exits early.
cleanup() { sh_ leaf1 'ip link set Ethernet4 up' >/dev/null 2>&1 || true; }
trap cleanup EXIT

echo "== 7. a link failure, and what recovery looks like =="
# leaf1's uplink to spine2 is its Ethernet4 (the third link in the topology, wired to eth2 in
# containerlab). The *SONiC port* is what has to be shut, not the container-side veth: measured on
# 2026-11-04, `ip link set eth2 down` leaves the session Established for 25s and counting, because
# syncd drives the port state and does not see the veth's carrier. `ip link set Ethernet4 down` drops
# the session to Idle within 5s, which is a failure the fabric can actually observe.
sh_ leaf1 'ip link set Ethernet4 down'
note_failed=0
for i in $(seq 1 30); do
  if ! vy leaf1 "show bgp neighbors 10.21.3.1" | grep -q "BGP state = Established"; then
    note_failed=1; break
  fi
  sleep 2
done
[ "$note_failed" -eq 1 ] && pass "the session to spine2 went down (the failure is observable)" \
  || fail "the session to spine2 stayed Established after its link was brought down"

# Recovery is a process, not an instant: after the session drops, FRR has to withdraw the dead path and
# reprogram the FIB, so a ping in the same second proves nothing either way. Measure how long it takes.
converged=0
start=$(date +%s)
for i in $(seq 1 30); do
  if sh_ leaf1 'ping -I 10.20.0.21 -c 2 -W 1 10.20.0.22' | grep -qE " 0% packet loss"; then
    converged=1; break
  fi
  sleep 2
done
elapsed=$(( $(date +%s) - start ))
if [ "$converged" -eq 1 ]; then
  pass "cross-leaf traffic recovered ${elapsed}s after one uplink failed (the other spine carries it)"
  echo "        leaf1's route to leaf2 after the failure:"
  vy leaf1 'show ip route 10.20.0.22' | grep -E "via|Known via" | head -3 | sed 's/^/          /'
else
  fail "cross-leaf traffic did not recover within 60s of one uplink failing: no redundancy in practice"
  vy leaf1 'show ip route 10.20.0.22' | head -6 | sed 's/^/        /'
fi

echo "== 8. restoring the link restores the session =="
sh_ leaf1 'ip link set Ethernet4 up'
restored=0
for i in $(seq 1 30); do
  if vy leaf1 "show bgp neighbors 10.21.3.1" | grep -q "BGP state = Established"; then
    restored=1; break
  fi
  sleep 2
done
[ "$restored" -eq 1 ] && pass "the session to spine2 came back and is Established" \
  || fail "the session to spine2 did not recover after the link was restored"

if sh_ leaf1 'ping -I 10.20.0.21 -c 3 -W 2 10.20.0.22' | grep -qE " 0% packet loss"; then
  pass "cross-leaf traffic works again after recovery"
else
  fail "cross-leaf traffic did not recover"
fi

echo
echo "fabric B: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ] || exit 1
