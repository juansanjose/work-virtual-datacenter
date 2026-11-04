# Cluster storage that is actually Proxmox storage

`proxmox-nfs` is the cluster's default StorageClass, and every volume it creates lives on the Proxmox
pool `lab-ssd` as a directory on the host. That is the point: lab state belongs on the Proxmox storage,
not inside whichever VM happens to be running.

```
pod  ->  PVC  ->  PV (Retain)  ->  NFSv4  ->  192.168.1.36:/srv/k8s  ->  zfs lab-ssd/k8s-volumes
```

## The three pieces

| Where | What | In this repo |
|---|---|---|
| Proxmox host | dataset `lab-ssd/k8s-volumes`, mountpoint `/srv/k8s`, exported over NFSv4 to `192.168.1.0/24` | `platform/host/nfs-export.sh` |
| Cluster nodes | `nfs-common`, because the kubelet mounts NFS in the node's own mount namespace | `platform/k8s/node-prep/nfs-client.yaml` |
| Cluster | `nfs-subdir-external-provisioner` 4.0.18 (app 4.0.2), class `proxmox-nfs`, default, `Retain` | `platform/k8s/storage/nfs-provisioner-values.yaml` |

This shape was chosen over a Proxmox CSI driver deliberately: it needs no PVE API token, no iSCSI, and
no disk hotplug into the VMs that make up the in-use cluster. The cost is that the volume is NFS, with
the limits listed at the end.

## Where the bytes are

A claim in namespace `foo` named `bar` becomes a directory named `<ns>-<pvc>-<pv>`, so the host tells
you exactly which claim and which volume it is:

```bash
kubectl -n slurm get pvc statesave-slurm-controller-0 -o jsonpath='{.spec.volumeName}'
ls -la /srv/k8s/
zfs list -o name,used,avail lab-ssd/k8s-volumes
```

## Prove it, do not assert it

`make verify-storage` (`bin/verify-storage.sh`) creates a claim and a pod, has the pod write a file,
and then checks, in order: the class exists and is default; the provisioner has a ready replica; the
claim binds; the pod runs and reads back what it wrote; **the file appears under `/srv/k8s` on the
host**; the data survives deleting the pod; deleting the claim leaves the volume `Released` and the
directory in place; and finally it takes its own volume away, so the drill is repeatable.

Step 4 is the only one that proves the storage is Proxmox's. The others prove the plumbing.

## The first thing it unblocked

The cluster's Slurm controller (`slinky`, namespace `slurm`) had a `statesave` volume claim that had
been **Pending for 23 hours**: its pod object was created at `2026-11-03T13:33:19Z`, and it only
reached `status.startTime = 2026-11-04T12:30:05Z`. The claim asked for a class the cluster did not
have, because no default StorageClass existed at all. The moment `proxmox-nfs` existed the provisioner
bound it, `slurmctld` started, and its state files (`clustername`, `last_config_lite`,
`priority_last_decay_ran`, uid 401) are now on the pool. A default StorageClass is a cluster-wide
change; that this one immediately fixed a stuck workload is evidence it was the missing piece rather
than a new dependency.

## Changing or removing it

```bash
# a class that keeps volumes after the claim is deleted (the chart's Retain is what the lab wants)
helm -n nfs-provisioner upgrade nfs-provisioner nfs-subdir-external-provisioner/nfs-subdir-external-provisioner \
  --reuse-values --set storageClass.reclaimPolicy=Delete

# stop it being the default, without uninstalling anything
kubectl patch storageclass proxmox-nfs -p '{"metadata":{"annotations":{"storageclass.kubernetes.io/is-default-class":"false"}}}'

# remove it, in the order that leaves no orphans
helm -n nfs-provisioner uninstall nfs-provisioner
kubectl -n node-prep scale ds/nfs-client-prep --replicas=0     # the package stays on the nodes
# host: remove the export line from /etc/exports, exportfs -ra, then (destroys data!)
# zfs destroy lab-ssd/k8s-volumes
```

Nodes keep `nfs-common` after the prep DaemonSet is scaled to zero. `apt-get remove nfs-common` on a
node is the way back, and nothing else on these nodes needs it.

## Limits, stated rather than implied

- **`ReadWriteMany` is offered and NFS honours it, but there is no fencing**: two pods writing the same
  files can corrupt them. `ReadWriteOnce` is the honest mode for anything that writes.
- **No per-claim quota.** The provisioner creates a directory, not an export; a pod with a 1Mi claim
  sees the whole 1.5 TiB dataset. Sizing is by convention here, not enforced.
- **The NFS server is the Proxmox host**, so a host reboot interrupts every volume in the cluster.
- **A PV snapshot is not a ZFS snapshot.** ZFS would give cheap instant snapshots of the pool, but
  nothing wires a Kubernetes VolumeSnapshot to `zfs snapshot`; today a backup of a claim is a copy
  from `/srv/k8s`.
- **`k8s-w1` needed the node prep, and got it automatically.** It was NotReady when this storage was set
  up, so its prep pod sat Pending. Its kubelet was re-enabled on 2026-11-04 (see
  `docs/evidence/vdc-cluster-node-w1.txt`), and within a minute the DaemonSet had installed `nfs-common`
  there with no action from anyone. All three nodes mount these volumes today.
