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
# Usage: bin/netlab-wait-ready.sh [prefix|-container names...]  (default clab-netlab-s1 s2)
set -uo pipefail

if [ "$#" -gt 1 ]; then
  NODES=("$@")
else
  NODES=(clab-netlab-s1 clab-netlab-s2)
fi

echo "== waiting for: ${NODES[*]} =="
for i in $(seq 1 40); do
  ok=0
  for n in "${NODES[@]}"; do
    v=$(docker exec "$n" vtysh -c 'show version' 2>/dev/null | head -1)
    r=$(docker exec "$n" supervisorctl status 2>/dev/null | grep -c RUNNING)
    ports=$(docker exec "$n" sh -c 'ls /sys/class/net | grep -c "^Ethernet0$"' 2>/dev/null)
    if grep -q FRR <<<"$v" && [ "${r:-0}" -ge 25 ] && [ "${ports:-0}" -ge 1 ]; then ok=$((ok + 1)); fi
  done
  if [ "$ok" -eq "${#NODES[@]}" ]; then
    echo "  all ${#NODES[@]} nodes ready after ~$((i * 10))s (control plane + daemons + port netdevs)"
    exit 0
  fi
  sleep 10
done
echo "  NOT ready after 400s; check 'docker exec <node> supervisorctl status'"
exit 1
