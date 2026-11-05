#!/usr/bin/env bash
# Phase 8's first requirement, read-only: what RDMA exists and what each kernel can actually load.
#
#   bin/rdma-inventory.sh
#
# The plan is explicit that this is per-kernel and not a blanket module load: "Verify availability for each
# host/guest kernel rather than loading every module blindly." So every kernel this lab touches is asked
# separately, and the answer for one kernel is never assumed for another.
#
# Nothing here changes anything: it loads no module, installs nothing and writes nothing outside the evidence
# file it is told to write. The one thing it does touch is the adopted cluster's workers, over SSH and
# read-only, because the only mlx5 in this environment is inside VM 102 and "does the guest see it" is a fact
# only that guest can answer.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
KEY=/root/.ssh/kubeovn_lab
SSH_OPTS=(-o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=8)
MODULES=(mlx5_core mlx5_ib ib_core ib_uverbs rdma_cm rdma_rxe)

say() { printf '  %s\n' "$*"; }
on()  { ssh -i "$KEY" "${SSH_OPTS[@]}" "$1" "$2" 2>/dev/null; }

echo "== the host (servidor) =="
kernel=$(uname -r)
say "kernel: $kernel"
for m in "${MODULES[@]}"; do
  if modinfo "$m" >/dev/null 2>&1; then say "  $m: available for this kernel"; else say "  $m: NOT available"; fi
done
loaded=$(lsmod | awk '$1 ~ /^(ib_|rdma_|mlx5|rxe)/ {printf "%s ", $1}')
say "loaded now: ${loaded:-none}"
say "devices: $(ls /sys/class/infiniband/ 2>/dev/null | tr '\n' ' ' || echo none)"
say "tools: rdma=$(command -v rdma >/dev/null && echo yes || echo no) ibv_rc_pingpong=$(command -v ibv_rc_pingpong >/dev/null && echo yes || echo no)"
say "physical NICs, from the passthrough map in versions.yaml: no mlx5 on the host (it is inside VM 102)"

echo "== the lab guests (el9, Whamcloud's patched kernel) =="
for spec in "130:192.168.1.130:the Lustre server" "131:192.168.1.131:Lustre client" "132:192.168.1.132:Lustre client, runs the k3s"; do
  id="${spec%%:*}"; rest="${spec#*:}"; ip="${rest%%:*}"; role="${rest##*:}"
  k=$(on "rocky@$ip" 'uname -r')
  avail=$(on "rocky@$ip" 'n=0; for m in mlx5_core mlx5_ib ib_core ib_uverbs rdma_cm rdma_rxe; do modinfo $m >/dev/null 2>&1 && n=$((n+1)); done; echo $n')
  tools=$(on "rocky@$ip" 'command -v ibv_rc_pingpong >/dev/null && echo yes || echo no')
  say "$id ($ip, $role): kernel ${k:-unreachable}, ${avail:-0}/6 modules available, verbs tools: ${tools:-no}"
done

echo "== the adopted cluster's workers, read-only =="
# The only mlx5 in this environment is passed through to VM 102 (k8s-w2). Whether the guest's kernel bound a
# driver to it, and how many ports it has, decides whether physical RoCE has two endpoints or one.
for spec in "k8s-w1:192.168.1.61" "k8s-w2:192.168.1.62"; do
  node="${spec%%:*}"; ip="${spec##*:}"
  k=$(on "ubuntu@$ip" 'uname -r')
  mlnx=$(on "ubuntu@$ip" "lspci 2>/dev/null | grep -ci mellanox")
  drv=$(on "ubuntu@$ip" "lsmod 2>/dev/null | awk '\$1 ~ /^mlx5/ {printf \"%s \", \$1}'")
  devs=$(on "ubuntu@$ip" 'ls /sys/class/infiniband/ 2>/dev/null | tr "\n" " "')
  say "$node ($ip): kernel ${k:-unreachable}, mellanox devices: ${mlnx:-0}, mlx5 modules: ${drv:-none loaded}, ib devices: ${devs:-none}"
done

echo "== what the guests' repositories provide, by version =="
say "$(on rocky@192.168.1.131 "dnf -q list available rdma-core libibverbs-utils 2>/dev/null | tail -2 | tr '\n' ' '")"

echo
say "Nothing was loaded, installed or changed. To build soft-RDMA on top of this: bin/rdma-soft-roce.sh"
