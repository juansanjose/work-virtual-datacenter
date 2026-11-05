#!/usr/bin/env bash
# Phase 7: bring up the Lustre server on the el9 guest, with TCP transport.
#
#   bin/lustre-server-up.sh
#
# Target: guest 130 (lustre-mds, Rocky 9), one combined MGS/MDS + one OSS.
# Devices: /dev/sdb the OST (10 GiB), /dev/sdc the MDT (5 GiB). Both are separate virtio disks on the pool,
# so the filesystem is built on its own devices rather than inside a file on somebody else's filesystem.
#
# Everything here is idempotent: re-running finds the packages installed, the filesystem formatted and the
# targets mounted, and says so instead of redoing it.
set -uo pipefail

HOST=192.168.1.130
USER_=rocky
KEY=/root/.ssh/kubeovn_lab
SSH=(ssh -i "$KEY" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=10 "$USER_@$HOST")
FSNAME=lab
REPO=http://downloads.whamcloud.com/public/lustre/lustre-2.17.0/el9.7

say() { printf '  %s\n' "$*"; }
run() { "${SSH[@]}" "$@"; }

# The MDT gets its own device, which is what makes "one combined MGS/MDS and one OSS with a dedicated OST"
# true rather than a description of a filesystem living inside the system disk.
if ! qm config 130 | grep -q "^scsi2:"; then
  say "adding the MDT device (5 GiB) to guest 130"
  qm set 130 --scsi2 "lab-ssd:5" >/dev/null || { say "could not add the MDT device"; exit 1; }
  say "  restarting 130 so it appears"
  qm stop 130 --timeout 30 >/dev/null 2>&1; sleep 3; qm start 130 >/dev/null
  for _ in $(seq 1 40); do run 'true' >/dev/null 2>&1 && break; sleep 5; done
fi

say "1. the Whamcloud repositories"
# Three repos, and the third is not optional: kmod-lustre-osd-ldiskfs requires ldiskfsprogs, which is the
# name Whamcloud's patched e2fsprogs provides. Without it the install stops with
# "nothing provides ldiskfsprogs >= 1.44.3.wc1 needed by kmod-lustre-osd-ldiskfs" -- which reads like a
# missing Lustre package and is actually a missing tooling dependency.
run "sudo tee /etc/yum.repos.d/whamcloud-e2fsprogs.repo >/dev/null <<'REPO'
[whamcloud-e2fsprogs]
name=Whamcloud e2fsprogs (ldiskfs tooling) el9
baseurl=http://downloads.whamcloud.com/public/e2fsprogs/latest/el9/
enabled=1
gpgcheck=0
REPO"
run "sudo tee /etc/yum.repos.d/whamcloud-lustre.repo >/dev/null <<'REPO'
[whamcloud-lustre-server]
name=Whamcloud Lustre 2.17.0 server (el9.7)
baseurl=$REPO/server/
enabled=1
gpgcheck=0
[whamcloud-lustre-client]
name=Whamcloud Lustre 2.17.0 client (el9.7)
baseurl=$REPO/client/
enabled=1
gpgcheck=0
REPO"
run "sudo dnf -q makecache" >/dev/null 2>&1 && say "  repositories reachable"

say "2. the server packages (this installs the patched kernel the server modules were built for)"
run "sudo dnf -y -q install lustre kmod-lustre-osd-ldiskfs lustre-osd-ldiskfs-mount" 2>&1 | tail -3 | sed 's/^/  /'
kernel=$(run "rpm -q kernel | grep lustre | tail -1" 2>/dev/null)
say "  installed kernel: ${kernel:-none found}"

if ! run "uname -r | grep -q lustre"; then
  say "3. rebooting into the Lustre kernel (the running kernel has no server modules)"
  run "sudo grubby --set-default /boot/vmlinuz-*lustre* && sudo reboot" >/dev/null 2>&1
  for _ in $(seq 1 60); do
    if run 'true' >/dev/null 2>&1 && run "uname -r" 2>/dev/null | grep -q lustre; then break; fi
    sleep 5
  done
fi
running=$(run "uname -r" 2>/dev/null)
case "$running" in
  *lustre*) say "  running the Lustre kernel: $running" ;;
  *) say "  STILL not on a Lustre kernel ($running): server modules cannot load"; exit 1 ;;
esac

say "4. the devices this guest was given"
run "lsblk -o NAME,SIZE,TYPE,MOUNTPOINT | sed 's/^/    /'" 2>/dev/null | tail -8

mdt=/dev/sdc
ost=/dev/sdb
say "5. formatting the targets (idempotent: skips anything already formatted)"
if run "sudo blkid $ost >/dev/null 2>&1"; then
  say "  $ost already carries a filesystem"
else
  run "sudo mkfs.lustre --fsname=$FSNAME --ost --index=0 --mgsnode=$HOST@tcp $ost" 2>&1 | tail -2 | sed 's/^/    /'
fi
if run "sudo blkid $mdt >/dev/null 2>&1"; then
  say "  $mdt already carries a filesystem"
else
  run "sudo mkfs.lustre --fsname=$FSNAME --mgs --mdt --index=0 $mdt" 2>&1 | tail -2 | sed 's/^/    /'
fi

say "6. mounting them"
run "sudo mkdir -p /lustre/mdt /lustre/ost"
run "mountpoint -q /lustre/mdt || sudo mount -t lustre $mdt /lustre/mdt"
run "mountpoint -q /lustre/ost || sudo mount -t lustre $ost /lustre/ost"
run "findmnt -t lustre -o TARGET,SOURCE,FSTYPE | sed 's/^/    /'" 2>/dev/null

say "7. what the clients will mount"
run "sudo lctl list_nids 2>/dev/null | sed 's/^/    /'"
say "  the target to give clients: $HOST@tcp:/$FSNAME"

say ""
say "memory on the host: $(free -m | awk 'NR==2 {printf "%s MiB available", $7}')"