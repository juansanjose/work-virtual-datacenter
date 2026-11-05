#!/usr/bin/env bash
# Phase 7, plan item 3: evaluate the HPE Lustre CSI driver for static PV/PVC access to the pre-created
# filesystem, on a cluster whose Kubernetes version is inside the driver's pinned matrix.
#
#   bin/lustre-csi-lab-up.sh
#
# Where this runs and why: upstream's sbin/README.md says the driver assumes the *host kernel* already has
# Lustre client capabilities (the image supplies mount.lustre, the modules come from the node). The adopted
# cluster's nodes run Ubuntu 24.04 on kernel 6.8.0-147 with no Lustre client, and building one there means
# compiling a kernel module on a node of a cluster that is in use. So the evaluation runs on lab guest 132,
# which is one of Phase 7's Lustre clients, with k3s pinned to a release inside the driver's matrix
# (v1.29-v1.34): the adopted cluster runs v1.36.5, which is outside it.
set -uo pipefail

REPO=/root/work/virtual-datacenter
KEY=/root/.ssh/kubeovn_lab
GUEST=192.168.1.132
SERVER=192.168.1.130
OTHER_CLIENT=192.168.1.131
K3S_VERSION=v1.34.13+k3s1
K3S_SHA=b9a7c47aab81db66d0253378ddea0d06f8a6dca4dace7a26db3f00fa2f0e3717
STATE=/srv/vdc/lustre-csi-lab
KUBECONFIG_OUT=$STATE/kubeconfig.yaml

say() { printf '  %s\n' "$*"; }
ssh_g() { ssh -i "$KEY" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=10 "rocky@$GUEST" "$@"; }
ssh_o() { local h="$1"; shift; ssh -i "$KEY" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=10 "rocky@$h" "$@"; }
mkdir -p "$STATE"

say "1. the guest must actually be a Lustre client, because the driver cannot supply the kernel modules"
if ! ssh_g "lsmod | grep -q '^lustre'"; then
  ssh_g "sudo modprobe lustre" || true
fi
if ! ssh_g "lsmod | grep -q '^lustre'"; then
  say "   the lustre module is not loaded on $GUEST: this evaluation cannot mean anything here"; exit 1
fi
say "   lustre module loaded on $GUEST (kernel $(ssh_g 'uname -r' 2>/dev/null))"

# Two mounts of one filesystem on one node is a configuration Lustre allows but does not need here, and it
# would make the result ambiguous: a pod could be reading the node's own mount rather than the driver's.
say "2. releasing the plain client mount on $GUEST, so the only mount is the driver's"
ssh_g "sudo umount /mnt/lustre 2>/dev/null; findmnt -n -t lustre -o SOURCE /mnt/lustre 2>/dev/null | grep -q . && echo '   still mounted' || echo '   not mounted'" 2>/dev/null | sed 's/^/ /'

say "3. k3s $K3S_VERSION, verified against upstream's own checksum"
if ! ssh_g "command -v k3s >/dev/null"; then
  ssh_g "curl -sSfLO https://github.com/k3s-io/k3s/releases/download/$(printf '%s' "$K3S_VERSION" | sed 's/+/%2B/')/k3s \
         && curl -sSfLO https://github.com/k3s-io/k3s/releases/download/$(printf '%s' "$K3S_VERSION" | sed 's/+/%2B/')/sha256sum-amd64.txt \
         && echo '$K3S_SHA  k3s' | sha256sum -c - \
         && sudo install -m 0755 k3s /usr/local/bin/k3s && echo '   binary installed and verified'" 2>&1 | grep -viE "Permanently" | sed 's/^/   /'
else
  say "   k3s is already installed"
fi

ssh_g "sudo tee /etc/systemd/system/k3s.service >/dev/null <<'UNIT'
[Unit]
Description=k3s server (lab, evaluating the Lustre CSI driver)
Documentation=https://docs.k3s.io/
After=network-online.target
Wants=network-online.target

[Service]
Type=notify
Environment=K3S_KUBECONFIG_OUTPUT=/etc/rancher/k3s/k3s.yaml
ExecStart=/usr/local/bin/k3s server --disable=traefik --disable=servicelb --disable=metrics-server
Restart=always
RestartSec=5
KillMode=process
LimitNOFILE=1048576
TimeoutStartSec=0
Delegate=yes

[Install]
WantedBy=multi-user.target
UNIT
sudo systemctl daemon-reload && sudo systemctl enable --now k3s >/dev/null 2>&1 && echo '   unit enabled and started'"

say "4. waiting for the node to be Ready"
for _ in $(seq 1 60); do
  if ssh_g "sudo /usr/local/bin/k3s kubectl get nodes --no-headers 2>/dev/null | grep -q ' Ready '"; then break; fi
  sleep 5
done
ssh_g "sudo /usr/local/bin/k3s kubectl get nodes -o wide --no-headers 2>/dev/null" 2>/dev/null | sed 's/^/   /'
ssh_g "sudo /usr/local/bin/k3s kubectl version 2>/dev/null | tail -2" 2>/dev/null | sed 's/^/   /'

say "5. the kubeconfig, kept with the other lab state rather than in the repo"
ssh_g "sudo cat /etc/rancher/k3s/k3s.yaml" 2>/dev/null | sed "s#https://127.0.0.1:6443#https://$GUEST:6443#" > "$KUBECONFIG_OUT"
chmod 600 "$KUBECONFIG_OUT"
say "   wrote $KUBECONFIG_OUT ($(stat -c %s "$KUBECONFIG_OUT") bytes, mode $(stat -c %a "$KUBECONFIG_OUT"))"
export KUBECONFIG="$KUBECONFIG_OUT"
kubectl get nodes --no-headers 2>/dev/null | sed 's/^/   from the host: /'

say "6. the driver: CSIDriver, node plugin, namespace"
kubectl apply -f "$REPO/platform/k8s/lustre-csi/00-namespace.yaml" 2>&1 | sed 's/^/   /'
kubectl apply -f "$REPO/platform/k8s/lustre-csi/10-csidriver.yaml" 2>&1 | sed 's/^/   /'
kubectl apply -f "$REPO/platform/k8s/lustre-csi/20-node-daemonset.yaml" 2>&1 | sed 's/^/   /'

say "7. waiting for the node plugin"
for _ in $(seq 1 60); do
  ready=$(kubectl -n lustre-csi-system get ds lustre-csi-node -o jsonpath='{.status.numberReady}' 2>/dev/null)
  [ "$ready" = "1" ] && break
  sleep 5
done
kubectl -n lustre-csi-system get pods -o wide --no-headers 2>/dev/null | sed 's/^/   /'
say "   CSIDriver: $(kubectl get csidriver lustre-csi.hpe.com -o jsonpath='{.metadata.name} attachRequired={.spec.attachRequired}' 2>/dev/null)"

say "8. the static volume, and a pod that writes to it"
kubectl apply -f "$REPO/platform/k8s/lustre-csi/30-example-pv.yaml" 2>&1 | sed 's/^/   /'
kubectl apply -f "$REPO/platform/k8s/lustre-csi/31-example-pvc.yaml" 2>&1 | sed 's/^/   /'
kubectl apply -f "$REPO/platform/k8s/lustre-csi/32-example-app.yaml" 2>&1 | sed 's/^/   /'
for _ in $(seq 1 40); do
  phase=$(kubectl get pod app-lustre -o jsonpath='{.status.phase}' 2>/dev/null)
  [ "$phase" = "Running" ] && break
  sleep 5
done
kubectl get pv pv-lustre-lab --no-headers 2>/dev/null | sed 's/^/   /'
kubectl get pvc pvc-lustre-lab --no-headers 2>/dev/null | sed 's/^/   /'
kubectl get pod app-lustre --no-headers 2>/dev/null | sed 's/^/   /'

say "9. what the driver actually mounted"
kubectl exec app-lustre -- sh -c 'mount | grep -i lustre; echo "---"; ls -l /mnt/lus' 2>/dev/null | sed 's/^/   /'
say "   what the pod wrote:"
kubectl exec app-lustre -- sh -c 'sha256sum /mnt/lus/pod-payload.txt; stat -c "%s bytes" /mnt/lus/pod-payload.txt' 2>/dev/null | sed 's/^/   /'

say "10. and the same bytes, read from the other client through the same filesystem"
pod_sha=$(kubectl exec app-lustre -- sha256sum /mnt/lus/pod-payload.txt 2>/dev/null | cut -d' ' -f1)
other_sha=$(ssh_o "$OTHER_CLIENT" "sudo sha256sum /mnt/lustre/pod-payload.txt 2>/dev/null | cut -d' ' -f1")
say "   from the pod (through the CSI driver): $pod_sha"
say "   from guest $OTHER_CLIENT:              $other_sha"
if [ -n "$pod_sha" ] && [ "$pod_sha" = "$other_sha" ]; then
  say "   MATCH: a Kubernetes workload's bytes are on the filesystem the other client reads"
else
  say "   MISMATCH or missing: this is the claim, so it is reported rather than smoothed over"
fi

say "11. teardown: deleting the pod must make the driver unmount the filesystem"
kubectl delete -f "$REPO/platform/k8s/lustre-csi/32-example-app.yaml" --wait=true >/dev/null 2>&1
for _ in $(seq 1 30); do
  mounted=$(ssh_g "findmnt -n -t lustre -o TARGET 2>/dev/null | grep -c ." 2>/dev/null)
  [ "${mounted:-0}" = "0" ] && break
  sleep 2
done
if [ "${mounted:-0}" = "0" ]; then
  say "   the node has no lustre mount left after the pod was deleted"
else
  say "   STILL MOUNTED on the node: the driver did not clean up ($mounted mount(s))"
fi
say "   the pod is gone; the claim and the PV remain, because the PV's reclaim policy is Retain:"
kubectl get pod app-lustre --no-headers 2>/dev/null | sed 's/^/     /'
kubectl get pvc pvc-lustre-lab --no-headers 2>/dev/null | awk '{print "     PVC:", $1, $2, $3}'
kubectl get pv pv-lustre-lab --no-headers 2>/dev/null | awk '{print "     PV:", $1, $5, $6}'

say "12. remount: a second pod reads what the first one wrote"
kubectl apply -f "$REPO/platform/k8s/lustre-csi/33-example-remount.yaml" >/dev/null 2>&1
for _ in $(seq 1 40); do
  phase=$(kubectl get pod app-lustre-read -o jsonpath='{.status.phase}' 2>/dev/null)
  { [ "$phase" = "Succeeded" ] || [ "$phase" = "Failed" ]; } && break
  sleep 3
done
kubectl get pod app-lustre-read --no-headers 2>/dev/null | sed 's/^/   /'
kubectl logs app-lustre-read 2>/dev/null | sed 's/^/     /'
second_sha=$(kubectl logs app-lustre-read 2>/dev/null | awk '/^[0-9a-f]{64}/ {print $1; exit}')
say "   first pod wrote:  $pod_sha"
say "   second pod read:  $second_sha"
if [ -n "$second_sha" ] && [ "$second_sha" = "$pod_sha" ]; then
  say "   MATCH: the filesystem remounted after teardown and the bytes survived it"
else
  say "   MISMATCH: the remount did not return the same bytes"
fi
say "13. and the second pod is unmounted too, once it exits"
for _ in $(seq 1 30); do
  mounted=$(ssh_g "findmnt -n -t lustre -o TARGET 2>/dev/null | grep -c ." 2>/dev/null)
  [ "${mounted:-0}" = "0" ] && break
  sleep 2
done
say "   lustre mounts on the node now: ${mounted:-?}"

say ""
say "memory on the host: $(free -m | awk 'NR==2 {printf "%s MiB available", $7}')"
say "to tear down: kubectl delete -f $REPO/platform/k8s/lustre-csi/33-example-remount.yaml, then 31, 30, 20, 10, 00; k3s stop/disable on $GUEST"