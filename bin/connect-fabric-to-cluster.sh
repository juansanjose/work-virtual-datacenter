#!/usr/bin/env bash
# Connect the containerlab/netlab fabric to the adopted Kubernetes cluster.
#
# The two networks are separate today: the fabric's nodes live on the host's containerlab management
# bridge, and the cluster's VMs live on vmbr0. The host is the only device on both, so the host is the
# router between them and this script installs the two halves of that path.
#
#   fabric node (10.0.0.x loopback, mgmt 192.168.121.x)  ~  host  ~  192.168.1.0/24  ~  cluster node
#
# Both halves are needed, and the reverse path is what makes pod traffic work: a pod's traffic leaving
# the cluster is masqueraded by Calico to the node's address, so the fabric replies to the node, not to
# the pod. Without that, the forward route alone gives ping replies to nobody.
#
# Addresses are read from the devices (each node's connected /32 is its loopback), so this follows the
# fabric instead of duplicating it in a second place that can drift. Idempotent: `ip route replace`.
#
# Usage: bin/connect-fabric-to-cluster.sh [topology] [--verify]
#   topology defaults to netlab (containers are named clab-<topology>-<node>)
set -uo pipefail

export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
TOPO="${1:-netlab}"
MODE="${2:-}"
VERIFY_ONLY=false
NO_VERIFY=false
case "$MODE" in
  --verify)    VERIFY_ONLY=true ;;
  --no-verify) NO_VERIFY=true ;;   # for boot: install the routes, do not wait for a pod
esac
PREFIX="clab-${TOPO}"
NODES=(s1 s2)
LOOPBACK_COVER="${LOOPBACK_COVER:-10.0.0.0/24}"

fail=0
ok()  { printf '  PASS  %s\n' "$1"; }
bad() { printf '  FAIL  %s\n' "$1"; fail=1; }

host_ip=$(ip -4 -o addr show scope global | awk '$2=="vmbr0"{split($4,a,"/"); print a[1]; exit}')
[ -n "$host_ip" ] || { echo "cannot find the host's address on vmbr0" >&2; exit 1; }
echo "host ${host_ip} is the router between vmbr0 and the fabric's management bridge"

# Each node's loopback (/32 it considers connected) and its management address.
declare -A LOOPBACK MGMT
for n in "${NODES[@]}"; do
  lb=$(docker exec "${PREFIX}-${n}" vtysh -c 'show ip route connected' 2>/dev/null | grep -oE '10\.0\.0\.[0-9]+/32' | head -1)
  mg=$(docker exec "${PREFIX}-${n}" ip -4 -o addr show eth0 2>/dev/null | awk '{split($4,a,"/"); print a[1]; exit}')
  if [ -z "$lb" ] || [ -z "$mg" ]; then
    bad "${PREFIX}-${n}: cannot read its loopback and management address (is the fabric up?)"
    continue
  fi
  LOOPBACK[$n]="$lb"; MGMT[$n]="$mg"
  echo "  ${n}: loopback ${lb} behind management ${mg}"
done
[ "$fail" -eq 0 ] || exit 1

if ! $VERIFY_ONLY; then
  echo "host routes: each fabric loopback to the node that owns it"
  for n in "${NODES[@]}"; do
    if ip route replace "${LOOPBACK[$n]}" via "${MGMT[$n]}"; then
      echo "  ${LOOPBACK[$n]} via ${MGMT[$n]}"
    else
      bad "${LOOPBACK[$n]}: could not install the host route"
    fi
  done

  echo "node routes: the fabric summary via the host"
  if ! node_ips=$(kubectl --request-timeout=15s get nodes -o jsonpath='{range .items[*]}{.status.addresses[?(@.type=="InternalIP")].address}{"\n"}{end}') ||
      [[ -z "$node_ips" ]]; then
    echo "  FAIL  no Kubernetes node addresses available" >&2
    exit 1
  fi
  while IFS= read -r ip; do
    ssh -n -i /root/.ssh/kubeovn_lab -o BatchMode=yes -o ConnectTimeout=8 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
        "ubuntu@${ip}" "sudo ip route replace ${LOOPBACK_COVER} via ${host_ip}" >/dev/null 2>&1 \
      && echo "  ${ip}: ${LOOPBACK_COVER} via ${host_ip}" \
      || bad "${ip}: could not install the route (wrong key, or sshd down?)"
  done <<< "$node_ips"
fi

echo "verify: a pod on the cluster reaching the fabric"
if $NO_VERIFY; then
  echo "  skipped (--no-verify: routes installed, pod check left to the operator)"
  echo; echo "fabric-to-cluster link: routes installed"; exit "$fail"
fi
pod="fabric-probe-$$"
kubectl -n default run "$pod" --image=busybox:1.36 --restart=Never --command -- sleep 60 >/dev/null 2>&1
for _ in $(seq 1 20); do
  [ "$(kubectl -n default get pod "$pod" -o jsonpath='{.status.phase}' 2>/dev/null)" = "Running" ] && break
  sleep 3
done
for n in "${NODES[@]}"; do
  target="${LOOPBACK[$n]%/*}"
  if kubectl -n default exec "$pod" -- ping -c2 -W2 "$target" >/dev/null 2>&1; then
    ok "a pod reached ${n}'s loopback ${target}"
  else
    bad "a pod could not reach ${target} (pod: $(kubectl -n default get pod "$pod" -o jsonpath='{.status.phase}' 2>/dev/null))"
  fi
done
kubectl -n default delete pod "$pod" --wait=false >/dev/null 2>&1

echo
[ "$fail" -eq 0 ] && echo "fabric-to-cluster link: OK" || echo "fabric-to-cluster link: FAILED"
exit "$fail"
