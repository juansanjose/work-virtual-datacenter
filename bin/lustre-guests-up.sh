#!/usr/bin/env bash
# Phase 7: the Lustre guests.
#
#   bin/lustre-guests-up.sh            create and start whatever is missing
#   bin/lustre-guests-down.sh          stop them (see the note at the end of this file)
#
# Three guests, because the phase needs one combined MGS/MDS + OSS and two clients:
#
#   130 lustre-mds   Rocky 9 (el9)   2 vCPU  3 GiB  20 GiB system disk + a DEDICATED 10 GiB OST disk
#   131 lustre-c1    Rocky 9 (el9)   1 vCPU  1 GiB  10 GiB
#   132 lustre-c2    Rocky 9 (el9)   1 vCPU  1 GiB  10 GiB
#
# The operating systems are not a preference, and the clients changed once the evidence came in:
#
#   - upstream publishes a Lustre SERVER build for el9 only in this release, with the patched kernel the
#     server modules were built against (storage/lustre/PLATFORM.md has the evidence).
#   - upstream publishes client packages for Ubuntu 24.04 too, but those modules are built for kernel
#     6.8.0-35 while the guest runs 6.8.0-147, and Lustre's modules are tied to an exact kernel. The Ubuntu
#     path therefore needs an in-guest build from lustre-source via module-assistant: twenty to forty minutes
#     of compiling on a one-vCPU guest, per client.
#   - el9 clients can use the prebuilt kmod-lustre-client for the same patched kernel the server runs, which
#     is minutes and no compiler at all.
#
# So both are el9, on one kernel, with prebuilt modules throughout. Ubuntu remains a valid client platform
# upstream; it is simply the slower one here, and the difference is recorded rather than discovered later.
#
# The OST is a second virtio device on the server guest, provisioned here and never touched by cloud-init, so
# the filesystem is something built on top of a disk rather than something a disk depends on. That is both
# plan item 2 and an acceptance clause.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
STORAGE=lab-ssd
BRIDGE=vmbr0
GATEWAY=192.168.1.1
PUBKEY=/root/.ssh/kubeovn_lab.pub
ISO_DIR=/var/lib/vz/template/iso
ROCKY_IMG="$ISO_DIR/Rocky-9-GenericCloud-Base.latest.x86_64.qcow2"
UBUNTU_IMG="$ISO_DIR/noble-server-cloudimg-amd64.img"

say() { printf '  %s\n' "$*"; }

[ -s "$PUBKEY" ] || { say "no public key at $PUBKEY"; exit 1; }
[ -s "$ROCKY_IMG" ] || { say "missing $ROCKY_IMG"; exit 1; }
[ -s "$UBUNTU_IMG" ] || { say "missing $UBUNTU_IMG"; exit 1; }

# create_guest <id> <name> <image> <memory_mb> <cores> <ip> <user> <disk_gb> [ost_gb]
create_guest() {
  local id="$1" name="$2" image="$3" mem="$4" cores="$5" ip="$6" user="$7" disk="$8" ost="${9:-}"

  if qm status "$id" >/dev/null 2>&1; then
    say "$id $name already exists ($(qm status "$id" | awk '{print $2}'))"
    return 0
  fi

  say "creating $id $name ($mem MiB, $cores vCPU, ${disk}G system${ost:+, ${ost}G OST})"
  qm create "$id" \
    --name "$name" \
    --memory "$mem" --cores "$cores" --cpu host \
    --ostype l26 --scsihw virtio-scsi-single \
    --net0 "virtio,bridge=$BRIDGE" \
    --serial0 socket --vga serial0 --agent enabled=1 \
    --ciuser "$user" --sshkeys "$PUBKEY" \
    --ipconfig0 "ip=$ip/24,gw=$GATEWAY" --nameserver 1.1.1.1 \
    --ide2 "$STORAGE:cloudinit" >/dev/null || return 1

  qm importdisk "$id" "$image" "$STORAGE" >/dev/null 2>&1 || { say "importdisk failed"; return 1; }
  local vol
  vol=$(qm config "$id" | awk '/^unused0:/ {print $2}')
  [ -n "$vol" ] || { say "could not find the imported disk on $id"; return 1; }
  qm set "$id" --scsi0 "$vol,discard=on,ssd=1" --boot "order=scsi0" >/dev/null || return 1
  qm resize "$id" scsi0 "${disk}G" >/dev/null 2>&1

  if [ -n "$ost" ]; then
    # The OST device: allocated on the pool like the system disk, and deliberately not attached to
    # cloud-init, so nothing formats it before mkfs.lustre does.
    qm set "$id" --scsi1 "$STORAGE:$ost" >/dev/null || return 1
  fi

  qm start "$id" >/dev/null || return 1
  say "  started $id"
}

create_guest 130 lustre-mds "$ROCKY_IMG"  3072 2 192.168.1.130 rocky  20 10
create_guest 131 lustre-c1  "$ROCKY_IMG"  1024 1 192.168.1.131 rocky 10
create_guest 132 lustre-c2  "$ROCKY_IMG"  1024 1 192.168.1.132 rocky 10

say ""
say "waiting for SSH on all three (cloud-init runs on first boot)"
for spec in "130:192.168.1.130:rocky" "131:192.168.1.131:rocky" "132:192.168.1.132:rocky"; do
  id="${spec%%:*}"; rest="${spec#*:}"; ip="${rest%%:*}"; user="${rest##*:}"
  ok=""
  for _ in $(seq 1 60); do
    if ssh -i /root/.ssh/kubeovn_lab -o BatchMode=yes -o StrictHostKeyChecking=no \
         -o UserKnownHostsFile=/dev/null -o ConnectTimeout=5 "$user@$ip" 'true' >/dev/null 2>&1; then
      ok=1; break
    fi
    sleep 5
  done
  if [ -n "$ok" ]; then
    kernel=$(ssh -i /root/.ssh/kubeovn_lab -o BatchMode=yes -o StrictHostKeyChecking=no \
               -o UserKnownHostsFile=/dev/null -o ConnectTimeout=5 "$user@$ip" 'uname -r' 2>/dev/null)
    say "$id $ip reachable as $user, kernel $kernel"
  else
    say "$id $ip did NOT answer; check the console with: qm terminal $id"
  fi
done

say ""
say "memory now: $(free -m | awk 'NR==2 {printf "%s MiB used, %s MiB available", $3, $7}')"
say ""
say "to take them down: qm stop <id> for 130 131 132. They are disposable lab capacity, and VMs 100-102 are"
say "not part of this phase."