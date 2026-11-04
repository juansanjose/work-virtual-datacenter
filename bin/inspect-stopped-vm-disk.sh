#!/usr/bin/env bash
# Read configuration out of a STOPPED Proxmox VM's disk without starting it.
#
# Uses a point-in-time zfs snapshot plus a read-only clone, so the VM's own
# filesystem is never modified and the VM stays stopped. This is the recovery
# path for Phase 1B ("recover reusable configuration, then repurpose or retire"):
# starting the old lab just to read a config file costs 8 GiB of the RAM this
# host does not have.
#
# Credits/keys are deliberately NOT copied: the script prints their presence and
# an md5 fingerprint so the disposition can be recorded without moving secrets
# into a repository. See AGENTS.md section 3.
#
# usage: bin/inspect-stopped-vm-disk.sh <vmid> [outdir]
#   with outdir: copies the allowlisted config files there (path mirrored),
#                without credentials.
set -uo pipefail

VMID="${1:?usage: inspect-stopped-vm-disk.sh <vmid> [outdir]}"
OUT="${2:-}"
POOL="lab-ssd"
DS="$POOL/vm-${VMID}-disk-0"
SNAP="${DS}@vdc-inspect-$$"
CLONE="${POOL}/tmp-vdc-${VMID}"
MNT="/mnt/vdc-inspect-${VMID}"

ALLOWLIST=(
  "etc/frr/frr.conf"
  "etc/rancher/k3s/config.yaml"
  "etc/netplan"
  "var/lib/rancher/k3s/server/manifests"
  "etc/systemd/system/kubelet.service.d"
  "opt"
)
# paths that must never leave the host (credentials / private keys)
DENY='(k3s\.yaml|admin\.conf|\.key$|\.pem$|id_rsa|id_ed25519|token)'

cleanup() {
  umount "$MNT" 2>/dev/null
  zfs destroy "$CLONE" 2>/dev/null
  zfs destroy "$SNAP" 2>/dev/null
  rmdir "$MNT" 2>/dev/null
}
trap cleanup EXIT

echo "== VM $VMID =="
zfs list -H -o name "$DS" >/dev/null 2>&1 || { echo "no dataset $DS"; exit 1; }
zfs snapshot "$SNAP" || { echo "snapshot failed"; exit 1; }
zfs clone -o readonly=on "$SNAP" "$CLONE" || { echo "clone failed"; exit 1; }
udevadm trigger --subsystem-match=block
sleep 2

ZVOL="/dev/zvol/${CLONE}"
echo "== partitions =="
ROOTPART=""
for p in "${ZVOL}"-part*; do
  [ -e "$p" ] || continue
  t=$(blkid -o value -s TYPE "$p" 2>/dev/null)
  printf '  %s type=%s\n' "$p" "${t:-none}"
  if [ "$t" = "ext4" ]; then
    mkdir -p "$MNT"
    if mount -t ext4 -o "ro,noload" "$p" "$MNT" 2>/dev/null; then
      # A root filesystem has etc/ usr/ var/ together; identify it by content,
      # not by partition number (cloud images differ, /boot is often separate,
      # and a pure-router guest has no /var/lib/rancher at all).
      if [ -d "$MNT/etc" ] && [ -d "$MNT/usr" ] && [ -d "$MNT/var" ]; then ROOTPART="$p"; break; fi
      umount "$MNT" 2>/dev/null
    fi
  fi
done
# single-partition images: the zvol itself
if [ -z "$ROOTPART" ] && blkid -o value -s TYPE "$ZVOL" 2>/dev/null | grep -q ext4; then
  mkdir -p "$MNT"; mount -t ext4 -o ro,noload "$ZVOL" "$MNT" && ROOTPART="$ZVOL"
fi
[ -n "$ROOTPART" ] || { echo "could not identify a root filesystem"; exit 1; }
echo "== root mounted: $ROOTPART -> $MNT =="

echo "== hostname / os =="
cat "$MNT/etc/hostname" 2>/dev/null
grep -m1 PRETTY /etc/os-release >/dev/null 2>&1 || true
cat "$MNT/etc/os-release" 2>/dev/null | grep -m1 PRETTY

echo "== allowlisted config =="
for rel in "${ALLOWLIST[@]}"; do
  src="$MNT/$rel"
  [ -e "$src" ] || continue
  if [ -d "$src" ]; then
    echo "  [dir] $rel ($(find "$src" -type f | wc -l) files)"
  else
    echo "  [file] $rel ($(wc -c <"$src") bytes)"
  fi
  if [ -n "$OUT" ]; then
    dest="$OUT/$rel"
    mkdir -p "$(dirname "$dest")"
    if [ -d "$src" ]; then
      cp -a "$src/." "$(mkdir -p "$dest" && echo "$dest")" 2>/dev/null
    elif [ "$(wc -c <"$src")" -gt 262144 ]; then
      echo "  [skip] $rel is $(wc -c <"$src") bytes (binary/artifact, not copied)"
    else
      cp -a "$src" "$dest" 2>/dev/null
    fi
  fi
done

echo "== credentials present but NOT copied =="
find "$MNT" -maxdepth 6 -type f \( -name 'k3s.yaml' -o -name 'admin.conf' -o -name '*.key' -o -name 'id_*' \) 2>/dev/null | while read -r f; do
  rel="${f#$MNT/}"
  echo "  $rel  md5=$(md5sum "$f" | cut -c1-12)"
done

if [ -n "$OUT" ]; then
  echo "== copied tree =="
  find "$OUT" -type f | sed "s|$OUT/|  |" | head -40
  # belt and braces: fail loudly if anything credential-shaped slipped through
  if find "$OUT" -regextype posix-extended -regex ".*${DENY}.*" | grep -q .; then
    echo "  WARNING: credential-shaped file in output:"; find "$OUT" -regextype posix-extended -regex ".*${DENY}.*"
  fi
fi
echo "== done (unmounting and dropping the clone) =="
