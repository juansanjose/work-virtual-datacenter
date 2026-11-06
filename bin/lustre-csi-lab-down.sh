#!/usr/bin/env bash
# Take down the Lustre CSI evaluation lab: the k3s cluster on the Phase 7 client guest 132, the driver objects,
# the example claim and volume, and the kubeconfig.
#
#   bin/lustre-csi-lab-down.sh          tear it all down
#   bin/lustre-csi-lab-down.sh --keep-k3s   remove the Kubernetes objects, leave the cluster running
#
# This exists because the lab had an up path and no down path, which is how an evaluation cluster ends up still
# running 31 hours later on a host whose binding constraint is RAM: k3s was enabled, so it also came back after
# a reboot, and one of the pods on it was the driver's node plugin holding a Lustre mount.
#
# What it does NOT touch: the Lustre filesystem itself, the server guest 130 and the client guests 131 and 132.
# Nothing here is about Lustre; it is about the one guest that was given a Kubernetes of its own to evaluate a
# CSI driver on. bin/lustre-csi-lab-up.sh recreates all of it.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CLIENT_IP=192.168.1.132
KUBECONFIG_PATH=/srv/vdc/lustre-csi-lab/kubeconfig.yaml
MANIFESTS="$REPO/platform/k8s/lustre-csi"
SSH="ssh -i /root/.ssh/kubeovn_lab -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null rocky@$CLIENT_IP"
FAIL=0
KEEP_K3S=0
[ "${1:-}" = "--keep-k3s" ] && KEEP_K3S=1

say() { printf '  %s\n' "$*"; }

echo "== 1. the Kubernetes objects, in reverse order =="
if [ -f "$KUBECONFIG_PATH" ]; then
  export KUBECONFIG="$KUBECONFIG_PATH"
  for f in 33-example-remount 32-example-app 31-example-pvc 30-example-pv 20-node-daemonset 10-csidriver 00-namespace; do
    [ -f "$MANIFESTS/$f.yaml" ] || continue
    if kubectl delete -f "$MANIFESTS/$f.yaml" --ignore-not-found --wait=true --timeout=60s >/dev/null 2>&1; then
      say "deleted $f"
    else
      FAIL=1
      say "could not delete $f (it may already be gone, or the cluster may be unreachable)"
    fi
  done
  if pods=$(kubectl get pods -A -o name --request-timeout=15s); then
    left=$(printf '%s\n' "$pods" | grep -cE "lustre-csi|app-lustre" || true)
    say "lab pods left: $left"
    [ "$left" -eq 0 ] || FAIL=1
  else
    say "could not query lab pods; cleanup is unverified"
    FAIL=1
  fi
else
  say "no kubeconfig at $KUBECONFIG_PATH, so there are no objects to reach"
fi

if [ "$KEEP_K3S" = "1" ]; then
  say "--keep-k3s: leaving the cluster running, as asked"
  echo; say "object cleanup finished (failures=$FAIL)"; exit "$FAIL"
fi

echo "== 2. the k3s cluster on $CLIENT_IP =="
# Disabled as well as stopped: the point of this script is that a finished evaluation does not come back after
# the next reboot and quietly hold RAM on a host that is short of it.
if ! $SSH 'set -e; sudo systemctl stop k3s; sudo systemctl disable k3s; ! systemctl is-active --quiet k3s; test "$(systemctl is-enabled k3s 2>/dev/null)" = disabled'; then
  say "could not verify k3s stopped and disabled; preserving the kubeconfig for recovery"
  exit 1
fi

echo "== 3. the kubeconfig, which the up script regenerates =="
if [ -f "$KUBECONFIG_PATH" ]; then
  rm -f "$KUBECONFIG_PATH" && say "removed $KUBECONFIG_PATH (it described a cluster that no longer runs)"
else
  say "already gone"
fi

echo "== 4. what is deliberately still up =="
for ip in 192.168.1.130 192.168.1.131 192.168.1.132; do
  state=$(ssh -i /root/.ssh/kubeovn_lab -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null rocky@$ip 'findmnt -t lustre -o TARGET --noheadings 2>/dev/null | head -1' 2>/dev/null)
  printf '  %s: lustre mount %s\n' "$ip" "${state:-none}"
done
say "the Lustre filesystem and its three guests are untouched: bin/lustre-csi-lab-down.sh is about the k3s"
say "cluster on 132, not about Lustre"

echo "== 5. the guest's memory, after =="
$SSH 'free -m | awk "NR==2{printf \"  guest %s: %s MiB used of %s\n\", \"192.168.1.132\", \$3, \$2}"' 2>/dev/null

echo
say "to bring it back: bin/lustre-csi-lab-up.sh"

exit "$FAIL"
