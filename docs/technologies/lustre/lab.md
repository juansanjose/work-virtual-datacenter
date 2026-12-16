# Lustre: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.


Run [the connection setup](../connections.md) first. Lustre separates metadata from file data. This lab has
both services on server VM130, with separate MDT/OST disks, and clients VM131/VM132. Its transport is TCP.
Kubernetes NFS volumes and this Lustre filesystem are separate storage projects.

## Restore the existing mounts after boot

On the R640, run `bin/lustre-mounts-apply.sh` after the guests are up. The script installs the systemd
units from `storage/lustre/`. VM130 starts the existing MDT and then the OST using their disk labels.
VM131 mounts the filesystem when a process first accesses `/mnt/lustre`. The script leaves VM132
available for the CSI and second-client exercises. It uses the disks and packages already installed.

## Inspect targets and mounts

```bash
qm status 130
qm status 131
qm status 132
ssh -i /root/.ssh/kubeovn_lab rocky@192.168.1.130 'findmnt -t lustre'
ssh -i /root/.ssh/kubeovn_lab rocky@192.168.1.131 'stat -f /mnt/lustre && findmnt -t lustre && lfs df /mnt/lustre'
ssh -i /root/.ssh/kubeovn_lab rocky@192.168.1.132 'findmnt -t lustre'
```

Expect MDT/OST targets on the server and a Lustre mount at `/mnt/lustre` on client 131. Client 132 may be
unmounted after the CSI evaluation; an empty mount listing there is not a broken filesystem. Its current
configuration is 3 GiB RAM, not the older 2 GiB figure in the initial Lustre notes.

Do not run server installation/formatting scripts as health checks. They install kernels and configure
storage devices. These exercises use the existing filesystem.

## Mount the second plain client if needed

This changes client 132. First verify the CSI cluster is stopped and there are no other users of the mount:

```bash
ssh -i /root/.ssh/kubeovn_lab rocky@192.168.1.132 'systemctl is-active k3s; findmnt -t lustre'
```

If k3s is active, finish the CSI tutorial's teardown instead of mixing both mount exercises.
If `/mnt/lustre` is unmounted and available for this exercise:

```bash
ssh -i /root/.ssh/kubeovn_lab rocky@192.168.1.132 \
  'sudo mkdir -p /mnt/lustre && sudo mount -t lustre 192.168.1.130@tcp:/lab /mnt/lustre'
```

Record whether you created this mount so you know whether to remove it later.

## Write nonempty bytes on one client and read on the other

```bash
proof="tutorial-$(date +%s).bin"
ssh -i /root/.ssh/kubeovn_lab rocky@192.168.1.131 \
  "findmnt -n -t lustre /mnt/lustre && sudo dd if=/dev/urandom of=/mnt/lustre/$proof bs=1024 count=64 status=none && sudo test -s /mnt/lustre/$proof && sudo sha256sum /mnt/lustre/$proof"
ssh -i /root/.ssh/kubeovn_lab rocky@192.168.1.132 \
  "findmnt -n -t lustre /mnt/lustre && sudo test -s /mnt/lustre/$proof && sudo sha256sum /mnt/lustre/$proof"
```

Pass means both mounts are Lustre, the file is nonempty, and both clients report the same hash for the
same name. Do not accept two empty-file hashes as a shared-data proof. Repeat with a different unique
name and the client roles reversed to test writes in both directions.

## Cleanup and diagnosis

Delete only your named proof file from either client:

```bash
ssh -i /root/.ssh/kubeovn_lab rocky@192.168.1.131 "sudo rm -- /mnt/lustre/$proof"
```

If you mounted 132 solely for this exercise, close users of that mount and unmount it with
`sudo umount /mnt/lustre` on 132. Leave client 131 and the server targets intact.
For failures, inspect `lfs df`, the exact mount source, the server's mounted targets and guest kernel logs.
A server VM being Running does not establish the targets are mounted. No failover, multi-OST striping or
physical RDMA performance is proven by this small shared-file test.

[Implementation and kernels](../../lustre.md) · [Project index](../README.md)
