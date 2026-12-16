#!/usr/bin/env bash
# Apply persistent mounts to the existing Lustre server and primary client.
set -euo pipefail

units="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../storage/lustre" && pwd)"
ssh_options=(-i /root/.ssh/kubeovn_lab -o BatchMode=yes -o ConnectTimeout=10)

install_units() {
  local guest=$1
  shift
  local unit
  for unit in "$@"; do
    ssh "${ssh_options[@]}" "rocky@$guest" \
      "sudo install -m 0644 /dev/stdin /etc/systemd/system/$unit" <"$units/$unit"
  done
  ssh -n "${ssh_options[@]}" "rocky@$guest" sudo systemctl daemon-reload
}

ssh -n "${ssh_options[@]}" rocky@192.168.1.130 \
  'test -b /dev/disk/by-label/lab-MDT0000 && test -b /dev/disk/by-label/lab-OST0000'
install_units 192.168.1.130 lustre-mdt.mount lustre-ost.mount
ssh -n "${ssh_options[@]}" rocky@192.168.1.130 \
  'sudo systemd-analyze verify lustre-mdt.mount lustre-ost.mount &&
   sudo systemctl enable --now lustre-ost.mount'

install_units 192.168.1.131 mnt-lustre.mount mnt-lustre.automount
ssh -n "${ssh_options[@]}" rocky@192.168.1.131 \
  'sudo systemd-analyze verify mnt-lustre.mount mnt-lustre.automount &&
   sudo systemctl enable mnt-lustre.automount &&
   { mountpoint -q /mnt/lustre || sudo systemctl start mnt-lustre.automount; }'
