#!/usr/bin/env bash
# Fabric B: losing a spine. The plan's line 196 asks for "a link failure produces observable recovery, and
# restoring the link restores reachability"; the existing verifier covers a single leaf uplink. This covers
# the failure that actually tests a two-spine design: one whole spine gone, and the fabric still forwarding.
#
#   bin/verify-fabric-b-spine-loss.sh
#
#            spine1 (AS65100, 10.20.0.11)      spine2 (AS65101, 10.20.0.12)
#              | Ethernet0 10.21.1.0/30          | Ethernet4 10.21.3.0/30
#           leaf1 (AS65201) 10.20.0.21        leaf2 (AS65202) 10.20.0.22
#              | Ethernet0 10.21.2.0/30          | Ethernet4 10.21.4.0/30
#
# spine1 is removed by shutting the leaf-side ports that face it, on both leaves. That is a real link-down on
# both ends at once (the ports are veth pairs), it is reversible in one command, and it does not stop a
# container, which on a SONiC node costs a full boot and loses the configuration.
set -uo pipefail

PREFIX=clab-fabricb
PASS=0
FAIL=0

pass() { printf '  PASS  %s\n' "$*"; PASS=$((PASS + 1)); }
fail() { printf '  FAIL  %s\n' "$*"; FAIL=$((FAIL + 1)); }
vy() { docker exec "${PREFIX}-$1" vtysh -c "$2" 2>/dev/null; }
sh_() { docker exec "${PREFIX}-$1" sh -c "$2" 2>/dev/null; }

# The port on each leaf that faces spine1, taken from the addresses rather than assumed:
#   leaf1 Ethernet0 = 10.21.1.2/30 (spine1), Ethernet4 = 10.21.3.2/30 (spine2)
#   leaf2 Ethernet0 = 10.21.2.2/30 (spine1), Ethernet4 = 10.21.4.2/30 (spine2)
SPINE1_PORTS="leaf1:Ethernet0 leaf2:Ethernet0"
LEAF1_LOOP=10.20.0.21
LEAF2_LOOP=10.20.0.22

# Never leave a spine disconnected, whatever happens below.
cleanup() {
  for spec in $SPINE1_PORTS; do
    sh_ "${spec%%:*}" "ip link set ${spec##*:} up" >/dev/null 2>&1 || true
  done
}
trap cleanup EXIT

# Established means Established, not "some output". On a FRR peer line the columns are:
#   spine1(10.21.1.1) 4 65100 442 452 20 0 0 07:14:23 3 4 spine1
#    $1               2 3     4   5   6  7 8 9        10 11 12
# so $9 is Up/Down and $10 is State/PfxRcd: an integer when the session is up, and Idle, Active or Connect
# when it is down. $9 was read as the state first and reported every session as down, which is exactly the
# kind of thing this script exists to tell apart.
peer_state() { vy "$1" 'show bgp summary' | awk -v p="$2" '$1 ~ "^"p"\\(" {print $10; exit}'; }
peer_uptime() { vy "$1" 'show bgp summary' | awk -v p="$2" '$1 ~ "^"p"\\(" {print $9; exit}'; }
is_count() { case "$1" in ''|*[!0-9]*) return 1 ;; *) return 0 ;; esac; }
established() {
  local node=$1 peer=$2
  for _ in $(seq 1 15); do
    is_count "$(peer_state "$node" "$peer")" && return 0
    sleep 2
  done
  return 1
}
# Established with nothing in the table is not converged: right after a session comes back the prefix count is
# still 0 for a moment, and accepting that would let this check pass while no route had actually returned.
converged() {
  local node=$1 peer=$2 n
  for _ in $(seq 1 20); do
    n=$(peer_state "$node" "$peer")
    is_count "$n" && [ "$n" -ge 1 ] && return 0
    sleep 2
  done
  return 1
}
not_established() {
  local node=$1 peer=$2 st
  for _ in $(seq 1 20); do
    st=$(peer_state "$node" "$peer")
    if [ -n "$st" ] && ! is_count "$st"; then return 0; fi
    sleep 2
  done
  return 1
}

cross_leaf() { sh_ leaf1 "ping -I $LEAF1_LOOP -c 3 -W 2 $LEAF2_LOOP" | grep -qE ' 0% packet loss'; }

echo "== 1. baseline: both spines in service, cross-leaf traffic on the wire =="
for n in spine1 spine2 leaf1 leaf2; do
  s=$(docker inspect -f '{{.State.Status}}' "${PREFIX}-$n" 2>/dev/null)
  [ "$s" = "running" ] && pass "$n is running" || fail "$n is not running (${s:-missing})"
done
for spec in "leaf1:spine1" "leaf1:spine2" "leaf2:spine1" "leaf2:spine2" "spine1:leaf1" "spine1:leaf2" "spine2:leaf1" "spine2:leaf2"; do
  n="${spec%%:*}"; p="${spec##*:}"
  if established "$n" "$p"; then pass "$n sees $p Established, receiving $(peer_state "$n" "$p") prefixes"; else fail "$n does not see $p Established (state: $(peer_state "$n" "$p"))"; fi
done
if cross_leaf; then pass "baseline: leaf1 loopback reaches leaf2 loopback"; else fail "baseline: cross-leaf ping already failing"; fi
spine1_paths=$(sh_ leaf1 "ip route get $LEAF2_LOOP" | head -1)
printf '        the path leaf1 is using now: %s\n' "$spine1_paths"

echo "== 2. spine1 goes away: both leaf ports facing it are shut =="
for spec in $SPINE1_PORTS; do
  sh_ "${spec%%:*}" "ip link set ${spec##*:} down"
  printf '        shut %s on %s\n' "${spec##*:}" "${spec%%:*}"
done

echo "== 3. the sessions to spine1 fall, and only those =="
for n in leaf1 leaf2; do
  if not_established "$n" spine1; then pass "$n's session to spine1 is no longer Established"; else fail "$n still shows spine1 Established after the ports were shut"; fi
done
for n in leaf1 leaf2; do
  if established "$n" spine2; then pass "$n's session to spine2 stayed Established, still receiving $(peer_state "$n" spine2) prefixes"; else fail "$n lost spine2 as well: the failure was not confined to one spine"; fi
done

echo "== 4. the datapath survives on the remaining spine =="
if cross_leaf; then
  pass "leaf1 loopback still reaches leaf2 loopback with spine1 gone"
else
  fail "cross-leaf traffic did not survive the loss of one spine"
  sh_ leaf1 "ping -I $LEAF1_LOOP -c 3 -W 2 $LEAF2_LOOP" | tail -2 | sed 's/^/        /'
fi
echo "        where it goes now: $(sh_ leaf1 "ip route get $LEAF2_LOOP" | head -1)"
if sh_ leaf1 "ip route get $LEAF2_LOOP" | grep -q "via 10.21.3.1"; then
  pass "leaf1 now reaches leaf2 through the spine2 link (10.21.3.1), not the spine1 link"
else
  fail "leaf1's path to leaf2 is not through spine2"
fi
if sh_ leaf1 'ip route show 10.20.0.0/24' | grep -q "10.21.1.1"; then
  fail "a route still points at spine1's link address after the port was shut"
else
  pass "no remaining route points at spine1's link address"
fi

echo "== 5. and the other spine has taken the whole table =="
if vy spine2 'show ip route bgp' | grep -q "$LEAF1_LOOP"; then pass "spine2 still has leaf1's loopback"; else fail "spine2 lost leaf1's loopback"; fi
if vy spine2 'show ip route bgp' | grep -q "$LEAF2_LOOP"; then pass "spine2 still has leaf2's loopback"; else fail "spine2 lost leaf2's loopback"; fi
printf '        spine2 BGP routes:\n'
vy spine2 'show ip route bgp' | grep -E '^B|^\s+\*' | head -6 | sed 's/^/          /'

echo "== 6. spine1 comes back =="
for spec in $SPINE1_PORTS; do
  sh_ "${spec%%:*}" "ip link set ${spec##*:} up"
done
for n in leaf1 leaf2; do
  if converged "$n" spine1; then pass "$n's session to spine1 is Established again and carrying $(peer_state "$n" spine1) prefixes"; else fail "$n is not converged with spine1 (state: $(peer_state "$n" spine1))"; fi
done
sleep 5
if cross_leaf; then pass "cross-leaf traffic still works after the spine returned"; else fail "cross-leaf traffic broke after the spine returned"; fi

# The kernel table only ever holds the best path, so "the path through spine1 is back" has to be asked of the
# BGP table, where both paths live. And the uptime is the evidence that the session really dropped: spine1's
# counts from seconds, spine2's from hours.
paths=$(vy leaf1 'show bgp ipv4 unicast 10.20.0.22/32' | grep -c "10.21.1.1")
if [ "${paths:-0}" -ge 1 ]; then
  pass "leaf1's BGP table has the path through spine1 again ($paths reference(s) to 10.21.1.1)"
else
  fail "spine1's path is not back in leaf1's BGP table"
fi
u1=$(peer_uptime leaf1 spine1); u2=$(peer_uptime leaf1 spine2)
printf '        session uptimes on leaf1: spine1=%s spine2=%s\n' "$u1" "$u2"
case "$u1" in
  00:0*) pass "spine1's session uptime reset ($u1), so it really went down and came back" ;;
  *) fail "spine1's session uptime is $u1, which does not look like a session that dropped" ;;
esac
case "$u2" in
  0*:*) pass "spine2's session was never disturbed ($u2)" ;;
  *) fail "spine2's session uptime is $u2, which suggests it dropped too" ;;
esac

echo
echo "fabric B spine loss: $PASS passed, $FAIL failed"
exit "$FAIL"
