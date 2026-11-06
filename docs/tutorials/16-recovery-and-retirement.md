# Check recovery state and the retirement archive

Run [the connection setup](00-start.md) first. Recovery starts by finding what failed and which resources
it owns. Retirement starts by proving an old asset's replacement and backup/disposition, before deleting
anything. These tutorials inspect both without changing VM allocation or deleting archived machines.

## Check host and cluster recovery

```bash
bin/verify-vm102.sh
qm list
free -h
zpool status -x
systemctl --failed --no-pager
kubectl get nodes
```

The VM102 checker expects the recovered VM to run with 24 GiB, at least 8 GiB host MemAvailable, all
three nodes Ready without memory pressure, and an active guest kubelet over SSH. A failed check names a
condition to investigate. It is not an automatic repair or an instruction to start another 48 GiB VM.
The host OOM killer previously killed VM102; memory headroom was part of the recovery, not only rebooting.

For historical OOM events:

```bash
journalctl -k --no-pager | grep -E 'oom-kill|Out of memory' | tail -15
journalctl -u 102.scope -n 20 --no-pager
```

Compare event times with the incident. An old failed scope is not a fresh OOM. The known stale
mlx5-sriov-vfs service points at a T4 PCI address rather than the passed-through ConnectX-5; clearing its
failure flag is not a fix. Reassigning that NIC is a separate infrastructure change.

## Audit the stopped labs

```bash
make verify-retirement
make retire-labs
```

The audit checks the seven stopped VMs, captured configurations, disks, snapshots and classification.
The newer Lustre VMs are classified as active experiments, not retirement candidates. The refreshed
2026-11-06 audit passed 64 checks; the older evidence file has 61. Use the current script's result.
The dry run explains which assets are eligible or refused and deletes nothing.

Read `inventory/retirement.yaml` next to `recovered/vm-configs/`. A copy of configuration is not a bootable
copy of its disk. The existing ZFS snapshots belong to the original volumes; deleting those volumes can
also remove their snapshots. They are not independent off-host backups.

## Inspect recovered configuration

```bash
ls recovered
ls recovered/vm-configs
cat docs/recovery.md
```

Recovered files can explain how a stopped lab was configured without booting it. Do not start VMs 110
through 122 simply because an old kubeconfig times out. A timeout to a deliberately stopped cluster is
expected and starting it would consume memory needed elsewhere.

No cleanup is needed for these checks. Do not add `--apply` to the retirement command as an exercise.
Deletion requires a separately reviewed asset/backup decision.

[Recovery incident](../vm102-recovery.md) · [Archive decisions](../retirement.md) · [Project index](README.md)
