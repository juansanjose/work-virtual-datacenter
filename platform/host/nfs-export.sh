#!/usr/bin/env bash
# The Proxmox-side half of cluster storage: a dataset on the lab pool, exported over NFSv4.
#
# Idempotent: running it again reports what is already there instead of changing anything. It is a
# script rather than three commands in a document because this is host state the cluster depends on,
# and the cluster's storage should be reconstructible from the repository.
#
#   ./platform/host/nfs-export.sh            # create and export
#   MOUNT=/srv/other ./platform/host/nfs-export.sh
#
# Uninstall: remove the export line from /etc/exports, `exportfs -ra`, `systemctl disable --now
# nfs-server`, then `zfs destroy <pool>/<dataset>` (which destroys the data).
set -euo pipefail

POOL="${POOL:-lab-ssd}"
DATASET="${DATASET:-k8s-volumes}"
MOUNT="${MOUNT:-/srv/k8s}"
SUBNET="${SUBNET:-192.168.1.0/24}"

say() { printf '  %s\n' "$*"; }

if [ "$(id -u)" -ne 0 ]; then
  echo "this has to run on the Proxmox host as root" >&2
  exit 1
fi
command -v zfs >/dev/null || { echo "zfs is not available: is this the Proxmox host?" >&2; exit 1; }

say "dataset ${POOL}/${DATASET} at ${MOUNT}"
if zfs list "${POOL}/${DATASET}" >/dev/null 2>&1; then
  say "already exists"
else
  zfs create -o "mountpoint=${MOUNT}" -o atime=off -o xattr=sa "${POOL}/${DATASET}"
  say "created"
fi
zfs list -o name,used,avail,mountpoint "${POOL}/${DATASET}" | sed 's/^/  /'

say "NFS server"
if ! command -v exportfs >/dev/null 2>&1; then
  say "installing nfs-kernel-server"
  DEBIAN_FRONTEND=noninteractive apt-get -qq update
  DEBIAN_FRONTEND=noninteractive apt-get -qq install -y nfs-kernel-server
fi
say "installed"

LINE="${MOUNT} ${SUBNET}(rw,sync,no_subtree_check,no_root_squash)"
if grep -qF "$LINE" /etc/exports 2>/dev/null; then
  say "already exported"
else
  echo "$LINE" >> /etc/exports
  say "added the export line"
fi
systemctl enable --now nfs-server >/dev/null
exportfs -ra
systemctl is-active nfs-server | sed 's/^/  nfs-server: /'
exportfs -v | sed 's/^/  /'

# Prove it with a real mount. Note the address: 127.0.0.1 is NOT in the exported subnet, so a loopback
# mount is refused ("access denied by server") even when everything is correct. Mount through the
# host's LAN address, which is the address the cluster nodes will use.
HOSTIP="$(ip -4 -o addr show scope global | awk '$2!="lo"{split($4,a,"/"); print a[1]; exit}')"
say "round-trip through ${HOSTIP}:${MOUNT}"
TMPMNT="$(mktemp -d)"
mount -t nfs "${HOSTIP}:${MOUNT}" "$TMPMNT"
echo "written through the share" > "$TMPMNT/.export-probe"
if [ -f "${MOUNT}/.export-probe" ]; then
  say "the write appeared on the pool: $(cat "${MOUNT}/.export-probe")"
  rm -f "${MOUNT}/.export-probe"
else
  say "FAILED: the write did not appear under ${MOUNT}"
  umount "$TMPMNT"; rmdir "$TMPMNT"
  exit 1
fi
umount "$TMPMNT"
rmdir "$TMPMNT"
say "ready for the cluster: next, platform/k8s/node-prep/nfs-client.yaml and the provisioner"
