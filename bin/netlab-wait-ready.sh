#!/usr/bin/env bash
# Wait until every node in a netlab/containerlab SONiC lab is fully booted.
#
# Why this is needed as a separate step: netlab's generated initial config runs
# from the containerclab `exec` path / `netlab initial` right after the container
# starts, but SONiC's syncd creates the port netdevices (EthernetN) later than the
# config database comes up. The generated script touches `Ethernet0` (mtu + admin
# up + mirrors the CONFIG_DB address onto the kernel netdev) and fails with
# "Cannot find device \"Ethernet0\"" if it runs too early. netlab's own comment in
# that script says it is idempotent, so the supported sequence is: deploy, wait,
# run `netlab initial` again.
#
# Usage: bin/netlab-wait-ready.sh [--before-config] [container-name ...]  (default clab-netlab-s1 s2)
set -uo pipefail

daemon=bgpd
if [[ "${1:-}" == --before-config ]]; then
  # The initial configuration enables bgpd. A fresh switch has zebra first.
  daemon=zebra
  shift
fi

if [ "$#" -gt 0 ]; then
  NODES=("$@")
else
  NODES=(clab-netlab-s1 clab-netlab-s2)
fi

echo "== waiting for: ${NODES[*]} =="
for i in $(seq 1 40); do
  ok=0
  for n in "${NODES[@]}"; do
    v=$(docker exec "$n" vtysh -c 'show version' 2>/dev/null | head -1)
    ports=$(docker exec "$n" sh -c 'ls /sys/class/net | grep -c "^Ethernet0$"' 2>/dev/null)
    if grep -q FRR <<<"$v" && docker exec "$n" pgrep -x "$daemon" >/dev/null 2>&1 && [ "${ports:-0}" -ge 1 ] &&
       { [[ "$daemon" == bgpd ]] || [[ "$(docker exec "$n" redis-cli ping 2>/dev/null)" == PONG ]]; }; then ok=$((ok + 1)); fi
  done
  if [ "$ok" -eq "${#NODES[@]}" ]; then
    echo "  all ${#NODES[@]} nodes ready after ~$((i * 10))s (control plane + daemons + port netdevs)"
    exit 0
  fi
  sleep 10
done
echo "  NOT ready after 400s; check 'docker exec <node> supervisorctl status'"
exit 1
