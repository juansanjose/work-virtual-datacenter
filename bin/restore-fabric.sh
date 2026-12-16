#!/usr/bin/env bash
# Docker can restart containers without restoring containerlab's veth links.
set -euo pipefail

case "${1:-}" in
  frr)
    if ! docker exec clab-vdc-frr-r1 ip link show eth1 >/dev/null 2>&1 ||
        ! docker exec clab-vdc-frr-r2 ip link show eth1 >/dev/null 2>&1; then
      clab deploy --reconfigure -t network/lab/frr-reference.clab.yml
    fi
    exec make verify-frr
    ;;
  netlab)
    if docker exec clab-netlab-s1 ip link show eth1 >/dev/null 2>&1 &&
        docker exec clab-netlab-s2 ip link show eth1 >/dev/null 2>&1; then
      if docker exec clab-netlab-s1 pgrep -x bgpd >/dev/null 2>&1 &&
          docker exec clab-netlab-s2 pgrep -x bgpd >/dev/null 2>&1; then
        exec make verify-netlab
      fi
      exec make netlab-configure
    fi
    if [[ -f network/netlab/netlab.lock ]]; then
      make netlab-down
    fi
    exec make netlab-up
    ;;
  fabric-b)
    exec bin/fabric-b-up.sh
    ;;
  *)
    printf 'Usage: %s {frr|netlab|fabric-b}\n' "$0" >&2
    exit 2
    ;;
esac
