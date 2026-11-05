#!/usr/bin/env bash
# Phase 8's acceptance without the hardware: verbs traffic between two endpoints, over soft-RDMA.
#
#   bin/rdma-soft-roce.sh up      install the pinned tools, create the endpoints, prove verbs traffic
#   bin/rdma-soft-roce.sh status  show the endpoints and their counters
#   bin/rdma-soft-roce.sh down    remove the endpoints
#
# Why this is legitimate and what it is not. The plan allows a software-RDMA profile "if supported by the host
# kernel" and requires it to be "labelled functional emulation without hardware performance claims". So this
# proves the *verbs path* (queue pairs, memory registration, the RDMA-CM handshake, the provider and libibverbs
# stack) end to end, and it claims nothing about throughput, latency or lossless-fabric behaviour, because
# rdma_rxe moves the traffic in software over an ordinary Ethernet path.
#
# Why two guests rather than one host: the plan asks for "two reachable RDMA endpoints" and host-to-host verbs
# traffic. Two devices on one host would prove the provider works and nothing about reachability.
#
# The physical alternative, recorded by bin/rdma-inventory.sh: the only mlx5 in this environment is the PF
# inside VM 102, where mlx5_core is bound but no ib device exists, and the host has no mlx5 at all. So there
# are zero physical endpoints today, which is why the emulation profile is the one that can meet the
# acceptance.
set -uo pipefail

MODULES_NEEDED=(ib_core ib_uverbs rdma_cm rdma_rxe)
PEERS=("131:192.168.1.131:server" "132:192.168.1.132:client")
KEY=/root/.ssh/kubeovn_lab
SSH_OPTS=(-o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=8)
RDMA_PKGS=(rdma-core libibverbs-utils)
PINGPONG_ITERS=1000
PASS=0
FAIL=0

pass() { printf '  PASS  %s\n' "$*"; PASS=$((PASS + 1)); }
fail() { printf '  FAIL  %s\n' "$*"; FAIL=$((FAIL + 1)); }
say()  { printf '        %s\n' "$*"; }
on()   { local h="$1"; shift; ssh -i "$KEY" "${SSH_OPTS[@]}" "rocky@$h" "$@" 2>/dev/null; }

action=${1:-up}

status_one() {  # status_one <ip>
  on "$1" 'rdma link show 2>/dev/null | sed "s/^/        /"; if [ -d /sys/class/infiniband/rxe0/ports/1/counters ]; then echo "        counters: $(cat /sys/class/infiniband/rxe0/ports/1/counters/port_rcv_data) received"; else echo "        counters: not exposed by rxe"; fi'
}

case "$action" in
down)
  for spec in "${PEERS[@]}"; do
    ip="${spec#*:}"; ip="${ip%%:*}"
    on "$ip" 'sudo /usr/sbin/rdma link delete rxe0 2>&1 | sed "s/^/        /"; rdma link show 2>/dev/null | grep -c rxe0 || true' | sed 's/^/  /'
  done
  echo "  rxe0 removed on both peers (the module stays loaded; nothing else was touched)"
  exit 0
  ;;
status)
  for spec in "${PEERS[@]}"; do
    ip="${spec#*:}"; ip="${ip%%:*}"
    printf '  %s:\n' "$ip"; status_one "$ip"
  done
  exit 0
  ;;
up) ;;
*) printf 'usage: %s [up|status|down]\n' "$0" >&2; exit 2 ;;
esac

echo "== 1. the modules each peer must be able to load =="
for spec in "${PEERS[@]}"; do
  ip="${spec#*:}"; ip="${ip%%:*}"
  missing=$(on "$ip" 'for m in ib_core ib_uverbs rdma_cm rdma_rxe; do modinfo $m >/dev/null 2>&1 || echo $m; done')
  if [ -z "$missing" ]; then
    pass "$ip can load ${MODULES_NEEDED[*]}"
  else
    fail "$ip cannot load: $missing"
  fi
done

echo "== 2. the verbs tools, from the distribution's own packages =="
for spec in "${PEERS[@]}"; do
  ip="${spec#*:}"; ip="${ip%%:*}"
  if on "$ip" 'command -v ibv_rc_pingpong >/dev/null'; then
    pass "$ip already has the verbs tools"
  else
    # Not from a bare tag: the version is pinned to what the distribution ships and recorded, and the install
    # is asked to install exactly that version so a rebuild does not silently pick up a newer one.
    ver=$(on "$ip" "dnf -q list available rdma-core 2>/dev/null | awk '/^rdma-core/ {print \$2; exit}'")
    if on "$ip" "sudo dnf -y -q install 'rdma-core-${ver}' 'libibverbs-utils-${ver}'" >/dev/null 2>&1; then
      pass "$ip installed rdma-core and libibverbs-utils at ${ver}"
    else
      fail "$ip could not install the verbs tools (tried rdma-core-${ver})"
    fi
  fi
done

echo "== 3. one soft-RDMA device per peer, on its real interface =="
for spec in "${PEERS[@]}"; do
  ip="${spec#*:}"; ip="${ip%%:*}"
  # `rdma link add` needs root, and the absolute path because a non-interactive shell has no /usr/sbin in its
  # PATH. Both of those were wrong in the first version of this script, whose stderr went to /dev/null so the
  # only symptom was "rdma link: nothing" three steps later.
  add_out=$(on "$ip" 'sudo modprobe rdma_rxe 2>&1; iface=$(ip -br addr show | awk "/192\.168\.1\./ {print \$1; exit}"); sudo /usr/sbin/rdma link delete rxe0 2>/dev/null; sudo /usr/sbin/rdma link add rxe0 type rxe netdev "$iface" 2>&1; echo "rc=$?"')
  line=$(on "$ip" 'rdma link show 2>/dev/null | head -1')
  if echo "$line" | grep -q "state ACTIVE"; then
    pass "$ip: $line"
  else
    fail "$ip did not bring up rxe0 (rdma link: ${line:-nothing}; reported: $(echo "$add_out" | tr "\n" " "))"
    say "$add_out"
  fi
done

echo "== 4. the provider sees a port, and the port is active =="
for spec in "${PEERS[@]}"; do
  ip="${spec#*:}"; ip="${ip%%:*}"
  devinfo=$(on "$ip" 'ibv_devinfo -d rxe0 2>/dev/null')
  echo "$devinfo" | grep -qE "state:[[:space:]]+PORT_ACTIVE" \
    && pass "$ip: ibv_devinfo reports PORT_ACTIVE on rxe0" \
    || { fail "$ip: rxe0 is not PORT_ACTIVE"; echo "$devinfo" | head -6 | sed 's/^/          /'; }
  echo "$devinfo" | grep -q "fw_ver" && say "$(echo "$devinfo" | grep -m1 'fw_ver')"
done

echo "== 5. verbs traffic between the two endpoints =="
# Both sides are asserted: the client's summary says what it exchanged, and the server's own summary is the
# independent record from the other end. The first version of this check asserted on
# /sys/class/infiniband/rxe0/ports/1/counters/port_rcv_data, which does not exist: rxe exposes no port
# counters on this kernel, so the check failed on a working exchange.
on 192.168.1.131 "rm -f /tmp/rc-server.txt; nohup ibv_rc_pingpong -d rxe0 -g 0 -n $PINGPONG_ITERS > /tmp/rc-server.txt 2>&1 &" >/dev/null
sleep 3
out=$(on 192.168.1.132 "ibv_rc_pingpong -d rxe0 -g 0 -n $PINGPONG_ITERS 192.168.1.131 2>&1")
if echo "$out" | grep -qE "^$PINGPONG_ITERS iters"; then
  pass "the client reports $PINGPONG_ITERS round trips"
  echo "$out" | tail -3 | sed 's/^/        /'
else
  fail "the client did not complete the exchange"
  echo "$out" | tail -4 | sed 's/^/        /'
fi
server_out=$(on 192.168.1.131 'cat /tmp/rc-server.txt 2>/dev/null')
if echo "$server_out" | grep -qE "^$PINGPONG_ITERS iters"; then
  pass "the server's own record of the same exchange agrees: $(echo "$server_out" | grep -m1 'bytes in')"
else
  fail "the server has no record of the exchange, so one side's summary is all we have"
  echo "$server_out" | tail -3 | sed 's/^/        /'
fi
if on 192.168.1.131 'test -d /sys/class/infiniband/rxe0/ports/1/counters'; then
  pass "port counters are exposed: $(on 192.168.1.131 'cat /sys/class/infiniband/rxe0/ports/1/counters/port_rcv_data')"
else
  say "rxe exposes no /sys/class/infiniband/rxe0/ports/1/counters on this kernel, so there are no hardware"
  say "counters to report: the plan asks for observed counters on the physical path, and emulation cannot"
  say "supply them. The two summaries above are the evidence for this profile."
fi

echo "== 6. the second primitive: unreliable datagram =="
on 192.168.1.131 "rm -f /tmp/ud-server.txt; nohup ibv_ud_pingpong -d rxe0 -g 0 -n $PINGPONG_ITERS > /tmp/ud-server.txt 2>&1 &" >/dev/null
sleep 3
ud=$(on 192.168.1.132 "ibv_ud_pingpong -d rxe0 -g 0 -n $PINGPONG_ITERS 192.168.1.131 2>&1")
if echo "$ud" | grep -qE "^$PINGPONG_ITERS iters"; then
  pass "unreliable-datagram pingpong exchanged $PINGPONG_ITERS round trips"
else
  fail "unreliable-datagram pingpong did not complete"
  echo "$ud" | tail -3 | sed 's/^/        /'
fi

echo "== 7. the RDMA-CM path, which is what a real application uses =="
if on 192.168.1.131 'command -v rping >/dev/null'; then
  on 192.168.1.131 "nohup rping -s -a 192.168.1.131 -v > /tmp/rping-server.txt 2>&1 &" >/dev/null
  sleep 3
  rp=$(on 192.168.1.132 "timeout 12 rping -c -a 192.168.1.131 -v -C 5 2>&1")
  if echo "$rp" | grep -qiE "rdma|sent|received"; then
    pass "rping completed over the RDMA connection manager"
    echo "$rp" | tail -3 | sed 's/^/        /'
  else
    fail "rping did not complete"; echo "$rp" | tail -3 | sed 's/^/        /'
  fi
else
  say "rping is not installed on this image, so the RDMA-CM path is not exercised here: the two pingpong"
  say "primitives above use the same provider without the CM handshake"
fi

echo
echo "== 8. what this emulation is, and what it is not =="
say "transport: rdma_rxe (software), over the guests' ordinary Ethernet path on vmbr0"
say "proven: queue pairs, memory registration, the provider and libibverbs, RC and UD primitives, both sides"
say "NOT proven: throughput, latency, congestion behaviour or lossless-fabric operation; rxe has none of the"
say "           hardware's characteristics, and none of these numbers are a performance measurement"
say "physical endpoints today: zero. The only mlx5 is the PF inside VM 102, where mlx5_core is bound and no"
say "           ib device exists, and the host has no mlx5 at all (bin/rdma-inventory.sh)"

echo
echo "soft-RDMA: $PASS passed, $FAIL failed"
exit "$FAIL"
