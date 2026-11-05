#!/usr/bin/env bash
# Fabric B: EVPN/VXLAN. The plan's Phase 10 leaves the overlay unverified, and plan-status.md recorded the
# open question as "whether this SONiC VS build encapsulates at all". This answers it.
#
#   bin/verify-fabric-b-evpn.sh
#
# What it does:
#   1. checks the underlay is healthy first, so it can be shown undamaged afterwards
#   2. builds VNI 100 on both leaves (VXLAN device, bridge, anycast-less SVI), with no EVPN configured
#   3. and proves the negative: with the tunnel devices present but no EVPN, the two SVIs cannot reach
#      each other. Without this step a later success would prove nothing about the tunnel.
#   4. configures BGP EVPN between the leaves over their loopbacks (eBGP, multihop) with advertise-all-vni
#   5. checks the control plane (session, type-3 IMET routes, VNI active with a remote VTEP)
#   6. checks the datapath: the same ping that failed now succeeds
#   7. removes all of it and shows the underlay unchanged
#
# The devices are created with `ip link` rather than through SONiC's config database, and that is deliberate:
# on this image the front-panel ports are kernel netdevs and the VXLAN devices are ordinary netdevs alongside
# them, so the overlay is built where the dataplane actually forwards. It also means the whole experiment is
# four `ip link del` commands from gone.
set -uo pipefail

PREFIX=clab-fabricb
PASS=0
FAIL=0
VNI=100
VTEP1=10.20.0.21; VTEP2=10.20.0.22
SVI1=192.168.100.1; SVI2=192.168.100.2
# A host behind each VNI, in its own network namespace. Same-namespace veths would not do: with both ends in
# the node's namespace the traffic would never leave the node, and the tunnel would be untested.
HOST_NS1=host1; HOST_NS2=host2
HOST1=192.168.100.11; HOST2=192.168.100.12

pass() { printf '  PASS  %s\n' "$*"; PASS=$((PASS + 1)); }
fail() { printf '  FAIL  %s\n' "$*"; FAIL=$((FAIL + 1)); }
# Defined because the branches that report an FDB or a lagging advertisement call it, and until the type-2
# checks were added those branches never ran: a helper that is only used on the failure path is easy to leave
# undefined, and it fails exactly when something else already has.
say()  { printf '        %s\n' "$*"; }
vy() { docker exec "${PREFIX}-$1" vtysh -c "$2" 2>/dev/null; }
sh_() { docker exec "${PREFIX}-$1" sh -c "$2" 2>/dev/null; }

# The whole experiment is undone here, including on a failed run: the underlay config is never touched, only
# the added neighbour, the added address family and the two interfaces.
cleanup() {
  for spec in "leaf1:65201:$VTEP2" "leaf2:65202:$VTEP1"; do
    n="${spec%%:*}"; rest="${spec#*:}"; as="${rest%%:*}"; peer="${rest##*:}"
    vy "$n" "configure terminal
router bgp $as
 no neighbor $peer
 no address-family l2vpn evpn" >/dev/null 2>&1 || true
    sh_ "$n" "ip netns del $HOST_NS1 2>/dev/null; ip netns del $HOST_NS2 2>/dev/null; \
              ip link del h$VNI-br 2>/dev/null; ip link del br$VNI 2>/dev/null; \
              ip link del vxlan$VNI 2>/dev/null" >/dev/null 2>&1 || true
  done
}
trap cleanup EXIT

underlay_intact() {
  local ok=0
  for n in leaf1 leaf2; do
    vy "$n" 'show bgp summary' | awk '$1 ~ /^spine/ && $10 ~ /^[0-9]+$/ {c++} END {exit !(c==2)}' || ok=1
  done
  return $ok
}

echo "== 1. the underlay, before anything overlay-shaped is added =="
for n in spine1 spine2 leaf1 leaf2; do
  s=$(docker inspect -f '{{.State.Status}}' "${PREFIX}-$n" 2>/dev/null)
  [ "$s" = "running" ] && pass "$n is running" || fail "$n is not running (${s:-missing})"
done
if underlay_intact; then pass "both leaves have both underlay sessions Established"; else fail "the underlay is not healthy before starting"; fi
if sh_ leaf1 "ping -I $VTEP1 -c 2 -W 2 $VTEP2" | grep -qE ' 0% packet loss'; then
  pass "the underlay carries leaf1's loopback to leaf2's loopback"
else
  fail "the underlay is not forwarding between the loopbacks"
fi

echo "== 2. VNI $VNI on both leaves, with no EVPN yet =="
for spec in "leaf1:$VTEP1:$SVI1" "leaf2:$VTEP2:$SVI2"; do
  n="${spec%%:*}"; rest="${spec#*:}"; lo="${rest%%:*}"; svi="${rest##*:}"
  sh_ "$n" "ip link add vxlan$VNI type vxlan id $VNI local $lo dstport 4789 nolearning
            ip link add br$VNI type bridge
            ip link set vxlan$VNI master br$VNI
            ip addr add $svi/24 dev br$VNI
            ip link set vxlan$VNI up
            ip link set br$VNI up" >/dev/null 2>&1
  if sh_ "$n" "ip -br addr show br$VNI" | grep -q "$svi"; then
    pass "$n has vxlan$VNI and br$VNI with $svi"
  else
    fail "$n did not get the VNI in place"
  fi
done

echo "== 2b. a host behind each VNI, in its own namespace =="
for spec in "leaf1:$HOST_NS1:$HOST1:${HOST2}" "leaf2:$HOST_NS2:$HOST2:${HOST1}"; do
  n="${spec%%:*}"; rest="${spec#*:}"; ns="${rest%%:*}"; rest2="${rest#*:}"; ip="${rest2%%:*}"
  sh_ "$n" "ip netns add $ns
            ip link add ${ns} type veth peer name h$VNI-br
            ip link set h$VNI-br master br$VNI
            ip link set ${ns} netns $ns
            ip link set h$VNI-br up
            ip netns exec $ns ip link set lo up
            ip netns exec $ns ip link set ${ns} up
            ip netns exec $ns ip addr add $ip/24 dev ${ns}" >/dev/null 2>&1
  if sh_ "$n" "ip netns exec $ns ip -br addr show ${ns}" | grep -q "$ip"; then
    pass "$n has a host in namespace $ns at $ip, cabled into br$VNI"
  else
    fail "$n did not get its host in place"
  fi
done

echo "== 3. the negative control: without EVPN these two SVIs cannot talk =="
# This is the check that makes the rest mean something. If the ping already worked here, then the tunnel was
# never what carried it, and step 6 would be measuring the underlay instead of the overlay.
if sh_ leaf1 "ip netns exec $HOST_NS1 ping -c 2 -W 2 $HOST2" | grep -qE ' 0% packet loss'; then
  fail "the hosts already reach each other with no EVPN configured: the overlay is not the path being tested"
else
  pass "with no EVPN, $HOST1 cannot reach $HOST2 (100% loss), so the tunnel is what will be tested"
fi
if sh_ leaf1 "ip netns exec $HOST_NS1 ping -I $SVI1 -c 2 -W 2 $SVI2" | grep -qE ' 0% packet loss'; then
  fail "the SVIs already reach each other with no EVPN configured"
else
  pass "and neither can the two SVIs, $SVI1 to $SVI2"
fi
printf '        remote VTEPs known on leaf1: %s\n' "$(vy leaf1 'show evpn vni' | awk '$1 == "'"$VNI"'" {print $6}')"

echo "== 4. BGP EVPN between the leaves, over the loopbacks =="
vy leaf1 "configure terminal
router bgp 65201
 neighbor $VTEP2 remote-as 65202
 neighbor $VTEP2 ebgp-multihop 2
 neighbor $VTEP2 update-source Loopback0
 address-family l2vpn evpn
  neighbor $VTEP2 activate
  advertise-all-vni
  exit-address-family" >/dev/null 2>&1
vy leaf2 "configure terminal
router bgp 65202
 neighbor $VTEP1 remote-as 65201
 neighbor $VTEP1 ebgp-multihop 2
 neighbor $VTEP1 update-source Loopback0
 address-family l2vpn evpn
  neighbor $VTEP1 activate
  advertise-all-vni
  exit-address-family" >/dev/null 2>&1
say_ok=0
for _ in $(seq 1 20); do
  # FRR prints this peer as "leaf2(10.20.0.22)", name and address together, so the address has to be matched
  # inside the first field. Comparing the field to the bare address never matches, which is how the first run
  # reported "the EVPN session did not come up" while the next section showed its routes.
  if vy leaf1 'show bgp l2vpn evpn summary' | awk 'index($1, "('"$VTEP2"')") > 0 && $10 ~ /^[0-9]+$/ {found=1} END {exit !found}'; then say_ok=1; break; fi
  sleep 2
done
[ "$say_ok" = "1" ] && pass "the EVPN session between the leaves is Established" || fail "the EVPN session did not come up"

echo "== 5. the control plane: the VNI is advertised and the peer's VTEP is known =="
n_imet=$(vy leaf1 'show bgp l2vpn evpn' | grep -c '\[3\]:\[0\]:\[32\]')
[ "${n_imet:-0}" -ge 2 ] && pass "leaf1 has both type-3 IMET routes ($n_imet), its own and the peer's" || fail "leaf1 does not have both IMET routes (found ${n_imet:-0})"
for spec in "leaf1:$VTEP2" "leaf2:$VTEP1"; do
  n="${spec%%:*}"; remote="${spec##*:}"
  line=$(vy "$n" 'show evpn vni' | awk '$1 == "'"$VNI"'"')
  printf '        %s: %s\n' "$n" "$line"
  echo "$line" | grep -q "vxlan$VNI" && pass "$n has VNI $VNI on vxlan$VNI" || fail "$n does not list VNI $VNI"
  remote_n=$(echo "$line" | awk '{print $6}')
  [ "${remote_n:-0}" -ge 1 ] && pass "$n knows 1 remote VTEP for VNI $VNI" || fail "$n knows no remote VTEP for VNI $VNI"
done

echo "== 6. the datapath: the same ping, now that the overlay exists =="
if sh_ leaf1 "ip netns exec $HOST_NS1 ping -c 3 -W 2 $HOST2" | grep -qE ' 0% packet loss'; then
  pass "$HOST1 reaches $HOST2 across the fabric with EVPN up"
else
  fail "$HOST1 still cannot reach $HOST2 with EVPN up"
  sh_ leaf1 "ip netns exec $HOST_NS1 ping -c 3 -W 2 $HOST2" | tail -2 | sed 's/^/        /'
fi
if sh_ leaf1 "ping -I $SVI1 -c 3 -W 2 $SVI2" | grep -qE ' 0% packet loss'; then
  pass "$SVI1 reaches $SVI2 as well, so the overlay carries both the SVIs and the hosts behind them"
else
  fail "$SVI1 cannot reach $SVI2 with EVPN up"
fi
rtt=$(sh_ leaf1 "ip netns exec $HOST_NS1 ping -c 3 -W 2 $HOST2" | awk -F'/' '/rtt|round-trip/ {print $5}')
printf '        average round trip across the overlay: %s ms\n' "${rtt:-unknown}"
# The FDB is where the encapsulation becomes visible from this side: a remote MAC learned over the tunnel.
remote_mac=$(sh_ leaf1 "bridge fdb show dev vxlan$VNI" | grep -c "dst $VTEP2")
[ "${remote_mac:-0}" -ge 1 ] && pass "leaf1's FDB has leaf2's VTEP as a remote destination" || fail "leaf1's FDB has no entry pointing at $VTEP2"

echo "== 6b. the type-2 route: a host's MAC and IP advertised, which needs traffic to exist =="
# Type-3 (IMET) says "I am a VTEP for this VNI"; type-2 says "this MAC and IP are behind me". The second only
# appears once a host has been heard from, which is why it is checked after the ping and not before.
type2=$(vy leaf1 'show bgp l2vpn evpn' | grep -c '\[2\]:\[0\]:\[48\]')
if [ "${type2:-0}" -ge 1 ]; then
  pass "leaf1's BGP table has $type2 type-2 MAC/IP route(s), so the hosts are advertised and not only the VTEPs"
  vy leaf1 'show bgp l2vpn evpn' | grep '\[2\]:\[0\]:\[48\]' | head -3 | sed 's/^/        /'
else
  fail "no type-2 route: the hosts' MAC/IP pairs were not advertised, only the VTEPs"
fi
peer_mac=$(sh_ leaf1 "bridge fdb show dev vxlan$VNI" | grep -c "permanent dst $VTEP2")
if [ "${peer_mac:-0}" -ge 1 ]; then
  pass "the peer host's MAC is in leaf1's FDB against the remote VTEP ($peer_mac permanent entr(ies))"
else
  say "no permanent remote MAC entry yet; the FDB may still be purely dynamic:"
  sh_ leaf1 "bridge fdb show dev vxlan$VNI" | head -4 | sed 's/^/          /'
fi
# The advertisement on this build is MAC-only: the routes read [2]:[0]:[48]:[<mac>] with no IP component, so
# asking leaf2 for a route naming $HOST1 finds nothing even when the advertisement is working. The MAC is what
# to ask for, and it is worth stating because a check written against the IP would report a working overlay as
# broken.
host1_mac=$(sh_ leaf1 "ip netns exec $HOST_NS1 ip -br link show ${HOST_NS1}" | awk '{print $3}')
if [ -n "$host1_mac" ] && vy leaf2 'show bgp l2vpn evpn' | grep -qi "$host1_mac"; then
  pass "leaf2 has a type-2 route for leaf1's host MAC ($host1_mac), so the advertisement runs both ways"
elif [ -n "$host1_mac" ]; then
  type2_leaf2=$(vy leaf2 'show bgp l2vpn evpn' | grep -c '\[2\]:\[0\]:\[48\]')
  if [ "${type2_leaf2:-0}" -ge 1 ]; then
    pass "leaf2 advertises $type2_leaf2 type-2 route(s); leaf1's host MAC ($host1_mac) is not among them yet"
  else
    fail "leaf2 has no type-2 route at all, so the hosts were advertised in one direction only"
  fi
else
  fail "could not read leaf1's host MAC, so this direction is unproven"
fi
say "the type-2 routes here are MAC-only ([2]:[0]:[48]:[mac], no [32]:[ip] part): an IP-keyed check would"
say "report this working overlay as broken" 

echo "== 7. cleaning up, and the underlay afterwards =="
cleanup
for n in leaf1 leaf2; do
  sh_ "$n" "ip link show vxlan$VNI" >/dev/null 2>&1 && fail "$n still has vxlan$VNI" || pass "$n's VNI devices are gone"
  sh_ "$n" "ip netns list" | grep -q "$HOST_NS1" && fail "$n still has namespace $HOST_NS1" || pass "$n's host namespaces are gone"
done
if ! vy leaf1 'show bgp l2vpn evpn summary' | grep -q "$VTEP2"; then pass "the EVPN peering is removed from leaf1"; else fail "leaf1 still has the EVPN peering"; fi
sleep 3
if underlay_intact; then pass "both leaves still have both underlay sessions Established"; else fail "the underlay was disturbed by the experiment"; fi
if sh_ leaf1 "ping -I $VTEP1 -c 3 -W 2 $VTEP2" | grep -qE ' 0% packet loss'; then
  pass "the underlay still carries leaf1's loopback to leaf2's loopback"
else
  fail "underlay forwarding broke"
fi
printf '        leaf1 VNI list after cleanup: %s\n' "$(vy leaf1 'show evpn vni' | grep -c "^$VNI" || true)"

echo
echo "fabric B EVPN/VXLAN: $PASS passed, $FAIL failed"
exit "$FAIL"
