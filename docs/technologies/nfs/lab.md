# NFS persistent storage: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.


Run [the connection setup](../connections.md) first. The `proxmox-nfs` StorageClass provisions directories from
an NFS export on the host's `lab-ssd` ZFS pool. A PersistentVolume (PV) represents the volume;
a PersistentVolumeClaim (PVC) asks for storage. A pod mounts the claim; bytes should exist
on the host and survive the pod being replaced.

## Inspect the path

```bash
kubectl get storageclass
kubectl -n nfs-provisioner get deployment,pods
kubectl get pvc -A
kubectl get pv
zfs list lab-ssd/k8s-volumes
ls -ld /srv/k8s
```

Expect `proxmox-nfs` as the default class and a ready provisioner. Follow a PV's claim reference, NFS
server and path with `kubectl describe pv PV_NAME`, replacing PV_NAME with a returned name.
This provisioner is not a CSI driver. A class existing does not establish that workers can mount it.

## Run the persistence exercise

This creates a unique `vdc-storage-proof-*` namespace, claims, pods and host directories. It writes small
markers, replaces a pod, checks the same markers, checks retention, tests Ready workers, then deletes its
own resources and directories. Run one instance at a time and leave SHARE/SC at their lab defaults.

```bash
make verify-storage
```

Pass requires zero failures, bytes observed under `/srv/k8s`, unchanged content after the pod replacement,
and cleanup. It does not prove per-PVC quota enforcement, storage redundancy or recovery from SSD loss.
The ZFS lab pool is a single disk; persistence across pod replacement is not a backup.

## Diagnose a failure and clean up

```bash
kubectl get pods,pvc -A
kubectl get pv
kubectl -n nfs-provisioner logs deployment/nfs-provisioner-nfs-subdir-external-provisioner --tail=30
```

If that deployment name differs, use the name returned by the earlier get command. A Pending claim points
toward provisioning; ContainerCreating with mount errors points toward NFS connectivity or a missing node
mount helper. Describe the exact failing pod/PVC and read Events.

The script normally cleans up. If interrupted, identify its exact namespace and PV claimRef before
deleting anything. Delete test pods before claims so pvc-protection can clear. A Released Retain PV and
its host directory may outlive the claim. Do not remove arbitrary `/srv/k8s` directories: NetBox, Slurm and
other projects store real state there.

[Storage implementation](../../storage.md) · [Project index](../README.md)
