#!/usr/bin/env bash
# Assert the FRR reference fabric actually exchanges routes.
#
# An Established session proves nothing: FRR >= 7.4 drops every inbound eBGP
# update unless an inbound policy (or `no bgp ebgp-requires-policy`) exists, and
# `show bgp summary` keeps showing a healthy peer while it does. So these
# assertions require BOTH the session state AND a non-empty received RIB, on both
# routers. They also assert bgpd is actually running, because the FRR image ships
# bgpd=no and a config-only check passes happily with no daemon at all.
#
# Usage: bin/verify-frr-reference.sh [topology-name]
set -uo pipefail

TOPO_NAME="${1:-vdc-frr}"
PREFIX="clab-${TOPO_NAME}"
fail=0

vtysh() { docker exec "${PREFIX}-$1" vtysh -c "$2" 2>/dev/null; }

check() { # check <label> <haystack> <needle>
  if grep -q -- "$3" <<<"$2"; then
    echo "  PASS  $1"
  else
    echo "  FAIL  $1 (missing: $3)"; fail=1
  fi
}

echo "== containers =="
for n in r1 r2; do
  state=$(docker inspect -f '{{.State.Status}}' "${PREFIX}-${n}" 2>/dev/null || echo absent)
  printf '  %-3s %s\n' "$n" "$state"
  [ "$state" = "running" ] || fail=1
done

echo "== daemons =="
for n in r1 r2; do
  if docker exec "${PREFIX}-${n}" pgrep -f frr/bgpd >/dev/null 2>&1; then
    echo "  PASS  $n bgpd running"
  else
    echo "  FAIL  $n bgpd NOT running (image ships bgpd=no: check the daemons bind)"; fail=1
  fi
done

echo "== data plane (before blaming BGP) =="
for n in r1 r2; do
  if docker exec "${PREFIX}-${n}" ip -br addr show eth1 2>/dev/null | grep -q '10\.20\.0\.'; then
    echo "  PASS  $n eth1 carries the /30"
  else
    echo "  FAIL  $n eth1 missing or unaddressed (a container restart after link wiring does this)"; fail=1
  fi
done
if docker exec "${PREFIX}-r1" ping -c2 -W2 10.20.0.2 >/dev/null 2>&1; then
  echo "  PASS  r1 -> r2 ICMP over the clab link"
else
  echo "  FAIL  r1 cannot reach r2 over the clab link"; fail=1
fi

echo "== r1 -> r2 =="
s1=$(vtysh r1 'show bgp neighbor 10.20.0.2')
check "r1 session Established" "$s1" "BGP state = Established"
r1_rib=$(vtysh r1 'show bgp ipv4 unicast')
check "r1 received 10.10.2.0/24 from r2" "$r1_rib" "10.10.2.0/24"

echo "== r2 -> r1 =="
s2=$(vtysh r2 'show bgp neighbor 10.20.0.1')
check "r2 session Established" "$s2" "BGP state = Established"
r2_rib=$(vtysh r2 'show bgp ipv4 unicast')
check "r2 received 10.10.1.0/24 from r1" "$r2_rib" "10.10.1.0/24"

echo "== prefix / path counts (from FRR's own summary line) =="
# The RIB rows are indented (" *>  10.10.1.0/24 ..."), so a '^[*>]' match would
# report zero prefixes on a fully populated table. Parse FRR's summary instead.
for n in r1 r2; do
  rib=$(vtysh "$n" 'show bgp ipv4 unicast')
  summary=$(grep -oE 'Displayed [0-9]+ routes and [0-9]+ total paths' <<<"$rib")
  routes=$(grep -oE 'Displayed [0-9]+' <<<"$summary" | grep -oE '[0-9]+')
  paths=$(grep -oE '[0-9]+ total paths' <<<"$summary" | grep -oE '[0-9]+')
  echo "  $n: ${summary:-<no summary line: the table did not render>}"
  if [ "${routes:-0}" -lt 1 ] || [ "${paths:-0}" -lt 1 ]; then
    echo "  FAIL  $n received RIB has no routes (session up with an empty RIB is the classic eBGP-policy failure)"; fail=1
  fi
done

echo
if [ "$fail" -eq 0 ]; then echo "RESULT: PASS"; else echo "RESULT: FAIL"; fi
exit "$fail"
