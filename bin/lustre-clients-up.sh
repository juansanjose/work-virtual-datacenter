#!/usr/bin/env bash
# Phase 7: the Lustre clients (el9, modules built by DKMS against the patched kernel).
#
#   bin/lustre-clients-up.sh
#
# Two guests (131, 132) mount 192.168.1.130@tcp:/lab.
#
# The sequence below is not the obvious one, and every step in it was learned by failing at it:
#
#   1. the patched kernel has to be installed FIRST, because kmod-lustre-client requires kernel symbols that
#      only that kernel provides. Without it: "nothing provides kernel(vfs_create) = 0x46947afc".
#   2. once the patched kernel is in, the prebuilt kmod refuses to install at all: it conflicts with
#      kernel-lustre, which that kernel provides. So the modules come from lustre-client-dkms. Whamcloud
#      publishes both, for different kernels, and dnf names the conflict only after the kernel is installed.
#   3. dkms comes from EPEL and libyaml-devel from CRB. Neither is in the Whamcloud repos or in Rocky's
#      defaults, and the failure reads as "No match for argument: dkms".
#   4. the guests need 2 GiB. At 1 GiB, `dnf makecache` is OOM-killed by the metadata alone, which looks
#      like a network problem and is not.
#   5. after the build, depmod has to run. DKMS reports "installed" and modprobe still says "Module lustre
#      not found", because the dependency cache predates the module.
#
# Why el9 clients rather than Ubuntu: upstream's Ubuntu client modules are built for kernel 6.8.0-35 while
# those guests run 6.8.0-147, so the Ubuntu path compiles from source through module-assistant as well.
set -uo pipefail

KEY=/root/.ssh/kubeovn_lab
SERVER_NID=192.168.1.130@tcp
FSNAME=lab
MOUNT=/mnt/lustre
LUSTRE=https://downloads.whamcloud.com/public/lustre/lustre-2.17.0/el9.7
E2FS=https://downloads.whamcloud.com/public/e2fsprogs/latest/el9
KERNEL=5.14.0-611.13.1_lustre.el9

say() { printf '  %s\n' "$*"; }

for spec in "131:192.168.1.131" "132:192.168.1.132"; do
  id="${spec%%:*}"; ip="${spec##*:}"
  S=(ssh -i "$KEY" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=10 "rocky@$ip")
  run() { "${S[@]}" "$@"; }

  say "=== guest $id ($ip) ==="
  # `findmnt -t lustre` exits 0 even when nothing matches, so it cannot be the guard: it reported "already
  # mounted" for a guest with no module, no package and no mount. Require actual output for this target.
  if run "findmnt -n -t lustre -o SOURCE $MOUNT 2>/dev/null | grep -q ."; then
    say "  already mounted: $(run "findmnt -n -t lustre -o SOURCE $MOUNT" 2>/dev/null)"
    continue
  fi
  say "  kernel: $(run 'uname -r' 2>/dev/null)"

  say "  1. repositories (client, the server tree for the kernel, and Whamcloud's e2fsprogs)"
  run "sudo tee /etc/yum.repos.d/whamcloud-lustre.repo >/dev/null <<REPO
[whamcloud-lustre-client]
name=Whamcloud Lustre 2.17.0 client (el9.7)
baseurl=$LUSTRE/client/
enabled=1
gpgcheck=0
[whamcloud-kernel]
name=Whamcloud server tree, for the patched kernel the modules are built against
baseurl=$LUSTRE/server/
enabled=1
gpgcheck=0
[whamcloud-e2fsprogs]
name=Whamcloud e2fsprogs (ldiskfs tooling) el9
baseurl=$E2FS/
enabled=1
gpgcheck=0
REPO"
  run "sudo dnf -y -q install epel-release dnf-plugins-core" >/dev/null 2>&1
  run "sudo dnf config-manager --set-enabled crb" >/dev/null 2>&1
  run "sudo dnf -q makecache" >/dev/null 2>&1 && say "     metadata cached"

  say "  2. the patched kernel"
  run "sudo dnf -y -q install 'kernel-$KERNEL'" 2>&1 | grep -viE "Permanently|^$" | tail -2 | sed 's/^/     /'
  say "  3. the tools the module build needs (EPEL and CRB, as noted above)"
  run "sudo dnf -y -q install dkms libyaml-devel" 2>&1 | grep -viE "Permanently|^$" | tail -2 | sed 's/^/     /'
  run "sudo dnf -y -q install 'kernel-devel-$KERNEL'" >/dev/null 2>&1

  if ! run "uname -r | grep -q lustre"; then
    say "  4. rebooting into the patched kernel"
    run "sudo grubby --set-default /boot/vmlinuz-$KERNEL.x86_64 >/dev/null && sudo reboot" >/dev/null 2>&1
    for _ in $(seq 1 60); do
      run 'true' >/dev/null 2>&1 && run "uname -r" 2>/dev/null | grep -q lustre && break
      sleep 5
    done
  fi
  running=$(run "uname -r" 2>/dev/null)
  case "$running" in
    *lustre*) say "     running: $running" ;;
    *) say "     still on $running; stopping rather than mounting nothing"; continue ;;
  esac

  say "  5. the client package, which builds the modules (about seven minutes on two vCPUs)"
  run "sudo dnf -y install 'kernel-devel-$KERNEL' lustre-client" 2>&1 | grep -viE "Permanently" | tail -3 | sed 's/^/     /'
  say "     dkms: $(run 'sudo dkms status 2>/dev/null | head -1' 2>/dev/null)"

  say "  6. depmod, without which modprobe cannot see the module it just installed"
  run "sudo depmod -a \$(uname -r)"
  run "sudo modprobe lustre"
  if [ -z "$(run "lsmod | awk '\$1==\"lustre\" {print \$1}'" 2>/dev/null)" ]; then
    say "     the module did not load; not attempting a mount that would fail"
    continue
  fi
  say "     the lustre module is loaded"

  say "  7. mounting $SERVER_NID:/$FSNAME"
  run "sudo mkdir -p $MOUNT"
  run "mountpoint -q $MOUNT || sudo mount -t lustre $SERVER_NID:/$FSNAME $MOUNT"
  run "findmnt -t lustre -o TARGET,SOURCE --noheadings | sed 's/^/     /'" 2>/dev/null
done

say ""
say "memory on the host: $(free -m | awk 'NR==2 {printf "%s MiB available", $7}')"