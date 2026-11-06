# The Lustre CSI driver, evaluated

Phase 7's item 3 asks for the HPE Lustre CSI driver to be evaluated for static PV/PVC access to the
pre-created filesystem, against its pinned compatibility matrix, and not to reuse an invented chart. This is
that evaluation: it works, and it is not installed on the adopted cluster, for two reasons that are worth
stating before the detail.

`docs/evidence/lustre-csi.txt` holds the run. `platform/k8s/lustre-csi/` holds the manifests, with their
provenance and every image pinned by digest.

## The two reasons it does not run on the adopted cluster

1. **The matrix.** Upstream states v0.1.8+ supports Kubernetes **v1.29-v1.34**. The adopted cluster runs
   **v1.36.5**, outside the range.
2. **The node prerequisite.** Upstream's `sbin/README.md`: *"It is assumed that the host kernel running the
   Lustre CSI driver container already has lustre client capabilities."* The image supplies `mount.lustre`;
   the kernel modules come from the node. The adopted cluster's nodes run Ubuntu 24.04 on kernel 6.8.0-147
   with no Lustre client, and `AGENTS.md` §6 forbids modifying VMs 100-102 without being asked. Meeting the
   prerequisite there means compiling a Lustre kernel module on a node of a cluster that is in use.

So the evaluation runs on lab capacity where both conditions hold: Phase 7's client guest, with k3s pinned to
**v1.34.13+k3s1** (inside the matrix), the driver's manifests at tag **v0.1.13**, and the driver image pinned
by digest.

## What it demonstrated

A `PersistentVolume` whose `volumeHandle` is `192.168.1.130@tcp:/lab`, a `PersistentVolumeClaim` bound to it,
and a pod that mounts it. Inside the pod:

    192.168.1.130@tcp:/lab on /mnt/lus type lustre (rw,seclabel,checksum,encrypt,flock,lazystatfs,...)

The pod wrote 135091 bytes; sha256 `692d2a8c…` inside the pod, and the **same** sha256 read from the other
Lustre client guest. The pod's directory listing also showed the files those two clients had written earlier,
so it is reading the shared filesystem rather than a plausible-looking empty mount.

## What is deployed, and why so little

Three objects: the namespace, the `CSIDriver` (`attachRequired: false`, because a filesystem is mounted and not
attached), and the node DaemonSet. Upstream's kustomize base is exactly these, and there is no controller
Deployment: static provisioning means only kubelet talks to the node plugin, nothing calls `CreateVolume`, and
no external-provisioner, attacher or snapshotter sidecar is needed. If this ever moved to dynamic provisioning
or snapshots, that is the piece that would have to be added.

## Reproducing it

    bin/lustre-csi-lab-up.sh

It releases the plain client mount on the guest first, so that the only Lustre mount is the driver's and the
result cannot be confused with the node's own mount. The kubeconfig it fetches is kept with the lab state
(`/srv/vdc/lustre-csi-lab/kubeconfig.yaml`, mode 600) rather than in the repo.

## The lifecycle, not just the mount

The script covers one mount, unmount and remount cycle, because the first run of it did not: it left its pod
running, so the unmount path was untested. Now: deleting the pod leaves no Lustre mount on the node, a second
pod mounts the filesystem again and reads the identical sha256 of what the first pod wrote, and it too is
unmounted when it exits. The pod goes; the PVC and the PV stay, which is what a `Retain` PV means.

## Why this ran on its own cluster, and why that cluster no longer exists

Two independent reasons, and the first one is the plan's own instruction (PLAN.md line 282): *evaluate the HPE
Lustre CSI driver for static PV/PVC access to this pre-created filesystem, checking its pinned Kubernetes
compatibility matrix*.

1. **The matrix.** Upstream states `v1.29-v1.34`; the adopted cluster runs v1.36.5 with v1.36.2 workers. An
   install there would be unsupported and would demonstrate nothing about a combination upstream tests.
2. **The node prerequisite.** The driver's node plugin supplies `mount.lustre`; the host kernel has to have the
   Lustre client. Checked rather than assumed: **all three nodes of the adopted cluster have zero Lustre modules
   loaded and zero `lustre.ko` files on disk**. Satisfying that means compiling a kernel module on a node of a
   cluster that is in use, which this project's rules forbid without being asked.

So the evaluation ran on lab capacity where both conditions hold: the Phase 7 client guest, which already had a
Lustre client, with k3s pinned to `v1.34.13+k3s1` inside the matrix. That is also the plan's stated shape for
experiments: network and storage experiments use their supported runtimes on separately budgeted lab capacity.

**That cluster is now gone, and the reason it was there for 31 hours is a fair complaint about how it was left
rather than about why it was created.** It had an up path and no down path, it was enabled at boot, and one of
its pods was holding a Lustre mount. `bin/lustre-csi-lab-down.sh` now exists and does all of it: the Kubernetes
objects in reverse order, then k3s stopped **and disabled**, then the kubeconfig removed (the up script
regenerates it). Measured effect: guest 132 went from 897 MiB to 412 MiB used. What it deliberately does not
touch is Lustre itself: guests 130 and 131 keep their mounts, and 132 keeps its client module and package, with
no mount because the driver unmounted when its pod was deleted, which is the end state the evidence already
recorded. `--keep-k3s` removes the objects and leaves the cluster, for the case where the cluster is wanted and
the lab is not.

## Not shown

No dynamic provisioning, no snapshots, and no multi-node scheduling: one node with one DaemonSet pod, so
ReadWriteMany across Kubernetes nodes is implied by Lustre but not demonstrated. (Two hosts sharing the
filesystem is demonstrated, in `docs/evidence/lustre-cluster.txt`.) No multi-OST striping, no quotas, no RDMA:
the transport is TCP, and the mlx5 hardware is inside VM 102. And section 5 of the evidence covers one
mount-unmount-remount cycle, not a pod that dies without being deleted nor a driver that fails mid-unmount.
