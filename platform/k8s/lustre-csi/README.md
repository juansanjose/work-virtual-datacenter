# Lustre CSI: static provisioning of the lab filesystem

The plan's Phase 7 item 3 asks for the HPE Lustre CSI driver to be evaluated for static PV/PVC access to the
pre-created filesystem, against its pinned Kubernetes compatibility matrix, and explicitly not to reuse an
invented chart. This directory holds that evaluation's manifests.

## Where these came from

Upstream `HewlettPackard/lustre-csi-driver`, **tag `v0.1.13`**, commit
`77ba4ffa6b56e4154f83790a4aa713a2313cabd9` (Apache-2.0), from the kustomize base at
`deploy/kubernetes/base/`. The manifests here are that base, with three deliberate changes:

1. every image is pinned by digest in addition to its tag (upstream uses tags only);
2. the example PV's `volumeHandle` is this lab's filesystem, `192.168.1.130@tcp:/lab`, not upstream's
   `10.1.1.113@tcp:/lushtx`;
3. files are named for their order, so they cannot be applied out of order by a shell glob.

## What is deliberately absent

Upstream's kustomize base is only three objects: the `CSIDriver`, the node DaemonSet, and its namespace. There
is no controller Deployment, and that is correct rather than an omission: static provisioning means the
`PersistentVolume` already exists and only kubelet talks to the node plugin. Nothing calls `CreateVolume`, so
no external-provisioner, attacher or snapshotter sidecar is needed. If this ever moved to dynamic provisioning
or snapshots, the controller sidecars would have to be added.

## The requirement that decides where this can run

Upstream's own `sbin/README.md` states it plainly: *"It is assumed that the host kernel running the Lustre CSI
driver container already has lustre client capabilities."* The driver image supplies `mount.lustre`; the
**kernel modules come from the node**. A node without a Lustre client cannot mount anything this driver
publishes, no matter what the pod spec says.

That is why the evaluation runs on a lab guest that already has the client (Phase 7's client guests) rather
than on the adopted cluster, whose nodes run Ubuntu 24.04 on kernel 6.8.0-147 with no Lustre client, and where
building one would mean compiling a kernel module on a node of a cluster that is in use.

## Pinned

| thing | pinned to |
|---|---|
| driver image | `ghcr.io/hewlettpackard/lustre-csi-driver@sha256:4f07b2242b1fb0aea23105827729d7329864acdf595ad838e01d0bba8782aea7` (tag 0.1.13) |
| node-driver-registrar | `sha256:0d23a6fd60c421054deec5e6d0405dc3498095a5a597e175236c0692f4adee0f` (v2.12.0) |
| livenessprobe | `sha256:33692aed26aaf105b4d6e66280cceca9e0463f500c81b5d8c955428a75438f32` (v2.14.0) |
| busybox | `sha256:05a79c7279f71f86a2a0d05eb72fcb56ea36139150f0a75cd87e80a4272e4e39` (1.34.1) |
| Kubernetes | the driver's matrix is v1.29-v1.34; the evaluation cluster runs v1.34.13, and the adopted cluster runs v1.36.5, which is outside it |
