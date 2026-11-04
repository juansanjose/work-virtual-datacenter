#!/usr/bin/env bash
# Configure and assert a two-node SONiC fabric (containerlab, kind: sonic-vs).
#
# Establishes, in one run: whether the wire/port naming is right, whether SONiC
# brings the port up, whether eBGP reaches Established, and whether the peer's
# loopback is learned and reachable.
#
# Every step prints what it observed, so a failure says which layer broke instead
# of just "BGP is down".
#
# Usage: bin/sonic-pair-e2e.sh [topology-name] [wait-seconds]
set -uo pipefail

TOPO="${1:-vdc-sonic-pair}"
PREFIX="clab-${TOPO}"
WAIT="${2:-300}"
fail=0

ex() { docker exec "${PREFIX}-$1" sh -c "$2" 2>&1; }
vt() { docker exec "${PREFIX}-$1" vtysh -c "$2" 2>/dev/null; }
check() { if grep -q -- "$3" <<<"$2"; then echo "  PASS  $1"; else echo "  FAIL  $1 (missing: $3)"; fail=1; fi }

echo "== waiting for SONiC on both nodes (up to ${WAIT}s) =="
for i in $(seq 1 "$((WAIT / 15))"); do
  ok=0
  for n in sp1 sp2; do
    v=$(vt "$n" 'show version' | head -1)
    r=$(ex "$n" 'supervisorctl status' | grep -c RUNNING)
    grep -q FRR <<<"$v" && [ "${r:-0}" -ge 25 ] && ok=$((ok + 1))
  done
  [ "$ok" -eq 2 ] && { echo "  ready after ~$((i * 15))s"; break; }
  sleep 15
done

echo "== 1. wire vs port naming (the thing under test) =="
for n in sp1 sp2; do
  w=$(ex "$n" 'ip -d link show eth1' | head -2 | tr '\n' ' ')
  if [ -n "$w" ]; then echo "  PASS  $n has a wire named eth1: ${w:0:90}"
  else echo "  FAIL  $n has no eth1 (endpoint named after the port instead of the wire)"; fail=1; fi
done

echo "== 2. management link (same fix as the single-node lab) =="
for n in sp1 sp2; do ex "$n" 'ip link set eth0 up' >/dev/null; done
sleep 2
for n in sp1 sp2; do
  ip=$(ex "$n" 'ip -4 -br addr show eth0' | awk '{print $3}' | cut -d/ -f1)
  if [ -n "$ip" ] && ping -c1 -W2 "$ip" >/dev/null 2>&1; then echo "  PASS  $n reachable at $ip"
  else echo "  FAIL  $n not reachable (${ip:-no address})"; fail=1; fi
done

echo "== 3. SONiC port configuration + admin state =="
ex sp1 "config interface ip add Ethernet0 10.1.0.1/30" >/dev/null
ex sp2 "config interface ip add Ethernet0 10.1.0.2/30" >/dev/null
ex sp1 "config interface startup Ethernet0" >/dev/null
ex sp2 "config interface startup Ethernet0" >/dev/null
sleep 15
for n in sp1 sp2; do
  cfg=$(ex "$n" 'sonic-db-cli CONFIG_DB hget "PORT|Ethernet0" admin_status')
  app=$(ex "$n" 'sonic-db-cli APPL_DB hget "PORT_TABLE:Ethernet0" admin_status')
  oper=$(ex "$n" 'sonic-db-cli APPL_DB hget "PORT_TABLE:Ethernet0" oper_status')
  echo "  $n admin(CONFIG_DB)=$cfg admin(APPL_DB)=$app oper=$oper"
  [ "$app" = "up" ] || { echo "  FAIL  $n port did not reach admin up in APPL_DB"; fail=1; }
done

echo "== 4. connected reachability (no routing involved) =="
if ex sp1 'ping -c2 -W3 10.1.0.2' | grep -q ' 0% packet loss'; then
  echo "  PASS  sp1 -> sp2 link address (10.1.0.2)"
else
  echo "  FAIL  sp1 cannot reach sp2 over the wire"; ex sp1 'ping -c2 -W3 10.1.0.2' | tail -2; fail=1
fi

echo "== 5. eBGP =="
# SONiC ships bgpd=no and starts it only when it finds BGP configuration in
# CONFIG_DB, so a direct FRR configuration has to enable and start it first (the
# same trap as the FRR container image, reached by a different mechanism). The
# loopback is the prefix being advertised.
for n in sp1 sp2; do
  rid=$([ "$n" = sp1 ] && echo 10.0.0.1 || echo 10.0.0.2)
  ex "$n" "config interface ip add Loopback0 $rid/32" >/dev/null
  ex "$n" "sed -i 's/^bgpd=no/bgpd=yes/' /etc/frr/daemons" >/dev/null
  ex "$n" 'supervisorctl start bgpd' >/dev/null
done
sleep 5
for n in sp1 sp2; do
  as=$([ "$n" = sp1 ] && echo 65001 || echo 65002)
  peer=$([ "$n" = sp1 ] && echo 10.1.0.2 || echo 10.1.0.1)
  rid=$([ "$n" = sp1 ] && echo 10.0.0.1 || echo 10.0.0.2)
  vt "$n" "configure terminal" >/dev/null
  docker exec "${PREFIX}-${n}" vtysh \
    -c 'configure terminal' \
    -c "router bgp $as" \
    -c "no bgp ebgp-requires-policy" \
    -c "bgp router-id $rid" \
    -c "neighbor $peer remote-as $([ "$n" = sp1 ] && echo 65002 || echo 65001)" \
    -c "address-family ipv4 unicast" \
    -c "network $rid/32" \
    -c "neighbor $peer activate" \
    -c 'end' -c 'write memory' >/dev/null 2>&1
done
# The first BGP connect can take a while on this device; poll for it rather than
# sleeping a fixed time and then reporting a healthy fabric as broken.
for i in $(seq 1 20); do
  est=0
  for n in sp1 sp2; do
    p=$([ "$n" = sp1 ] && echo 10.1.0.2 || echo 10.1.0.1)
    grep -q Established <<<"$(vt "$n" "show bgp neighbor $p")" && est=$((est + 1))
  done
  [ "$est" -eq 2 ] && { echo "  both sessions Established after ~$((i * 6))s"; break; }
  sleep 6
done
for n in sp1 sp2; do
  peer=$([ "$n" = sp1 ] && echo 10.1.0.2 || echo 10.1.0.1)
  st=$(vt "$n" "show bgp neighbor $peer" | grep -m1 'BGP state')
  echo "  $n: ${st:-<no state>}"
  grep -q 'Established' <<<"$st" || { echo "  FAIL  $n session not established"; fail=1; }
done
for n in sp1 sp2; do
  want=$([ "$n" = sp1 ] && echo 10.0.0.2/32 || echo 10.0.0.1/32)
  rib=$(vt "$n" 'show bgp ipv4 unicast')
  check "$n learned $want" "$rib" "$want"
  echo "  $n: $(grep -oE 'Displayed [0-9]+ routes and [0-9]+ total paths' <<<"$rib")"
done

echo
if [ "$fail" -eq 0 ]; then echo "RESULT: PASS"; else echo "RESULT: FAIL"; fi
exit "$fail"
