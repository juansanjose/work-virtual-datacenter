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

pass() { printf '  PASS  %s\n' "$*"; PASS=$((PASS + 1)); }
fail() { printf '  FAIL  %s\n' "$*"; FAIL=$((FAIL + 1)); }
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
    sh_ "$n" "ip link del br100 2>/dev/null; ip link del vxlan100 2>/dev/null" >/dev/null 2>&1 || true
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

echo "== 3. the negative control: without EVPN these two SVIs cannot talk =="
# This is the check that makes the rest mean something. If the ping already worked here, then the tunnel was
# never what carried it, and step 6 would be measuring the underlay instead of the overlay.
if sh_ leaf1 "ping -I $SVI1 -c 2 -W 2 $SVI2" | grep -qE ' 0% packet loss'; then
  fail "the SVIs already reach each other with no EVPN configured: the overlay is not the path being tested"
else
  pass "with no EVPN, $SVI1 cannot reach $SVI2 (100% loss), so the tunnel is what will be tested"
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
if sh_ leaf1 "ping -I $SVI1 -c 3 -W 2 $SVI2" | grep -qE ' 0% packet loss'; then
  pass "$SVI1 reaches $SVI2 across the fabric with EVPN up"
else
  fail "$SVI1 still cannot reach $SVI2 with EVPN up"
  sh_ leaf1 "ping -I $SVI1 -c 3 -W 2 $SVI2" | tail -2 | sed 's/^/        /'
fi
rtt=$(sh_ leaf1 "ping -I $SVI1 -c 3 -W 2 $SVI2" | awk -F'/' '/rtt|round-trip/ {print $5}')
printf '        average round trip across the overlay: %s ms\n' "${rtt:-unknown}"
# The FDB is where the encapsulation becomes visible from this side: a remote MAC learned over the tunnel.
remote_mac=$(sh_ leaf1 "bridge fdb show dev vxlan$VNI" | grep -c "dst $VTEP2")
[ "${remote_mac:-0}" -ge 1 ] && pass "leaf1's FDB has leaf2's VTEP as a remote destination" || fail "leaf1's FDB has no entry pointing at $VTEP2"

echo "== 7. cleaning up, and the underlay afterwards =="
cleanup
for n in leaf1 leaf2; do
  sh_ "$n" "ip link show vxlan$VNI" >/dev/null 2>&1 && fail "$n still has vxlan$VNI" || pass "$n's VNI devices are gone"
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
