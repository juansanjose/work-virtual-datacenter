# Retirement completed: 2026-11-06

VMs 110–113 (kube-ovn lab) and 120–122 (DRA lab) were stopped, backed up, audited and destroyed. The DRA capability was intentionally removed with the owner’s explicit confirmation; no replacement allocation exercise is claimed. VMs 100–102 and Lustre guests 130–132 remain.

## Recovery material

Full Proxmox archives are under `/var/lib/vz/dump/vdc-retirement/`, protected as root-only files. All seven archives passed `zstd -t` and `vma verify`; SHA256 values and exact paths are in [the retirement inventory](../inventory/retirement.yaml). They are independent of the deleted ZFS volumes but remain on the same physical host. This is not off-host disaster recovery.

The VM110 archive was restored successfully as stopped VM190 on `lab-ssd`. Its configuration and disks were inspected without booting it; the temporary VM was then destroyed. Restore a backup to an unused ID with `qmrestore BACKUP UNUSED_ID --storage lab-ssd --unique 1`, then review networking, addresses and PCI passthrough before any boot.

Recovered non-secret configuration remains under [recovered/](../recovered). Old kubeconfigs were moved to the private archive’s `kubeconfigs/` directory. Source experiments in `/root/work/lab/dra-kubevirt` and `/root/work/ideas/infiniband/experiments/dra-k8s` were preserved.

## Audit

`bin/verify-retirement.sh` checks archive hashes, recorded verification, recovered configuration, retired VM and volume absence, and that the adopted VMs remain running. `bin/retire-labs.sh` requires this audit before deletion and updates state after each successful removal. It refuses already-retired assets and protected cluster IDs.

Logs are under `/srv/vdc/tutorial-results/2026-11-06-cleanup/`: `backups.log`, `backup-verification.log`, `restore-test.log`, `retirement.log` and `retirement-after.log`.
