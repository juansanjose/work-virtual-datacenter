# Lustre: a lab filesystem with two clients

Phase 7 of the plan asks for Lustre. What is built here is small on purpose: one server guest holding both an
MGS/MDS and an OSS, two client guests, TCP transport, and the shared-namespace property demonstrated rather
than asserted. The evidence, including the five failures that shaped the order of the setup, is in
`docs/evidence/lustre-cluster.txt`.

## What runs

| guest | role | platform | memory |
|---|---|---|---|
| 130 `lustre-mds` | MGS + MDS + OSS, MDT on `/dev/sdc`, OST on `/dev/sdb` | Rocky 9, kernel `5.14.0-611.13.1_lustre.el9` | 3 GiB |
| 131 `lustre-c1` | client, mounts `192.168.1.130@tcp:/lab` | Rocky 9, same kernel | 2 GiB |
| 132 `lustre-c2` | client, same mount | Rocky 9, same kernel | 2 GiB |

    bin/lustre-guests-up.sh      the three guests on the lab-ssd pool
    bin/lustre-server-up.sh      repositories, patched kernel, MDT and OST formatted and mounted
    bin/lustre-clients-up.sh     per client: patched kernel, module build, depmod, mount

All three are idempotent.

## The decision that had to be made from evidence

The supported server platform is Enterprise Linux 9, and not as a preference: upstream publishes a server
build (with its own patched kernel) only for el9 in this release, and the Ubuntu 24.04 tree is client only.
`storage/lustre/PLATFORM.md` records that survey.

The clients then had to be decided the same way, and the first answer was wrong:

- upstream publishes `lustre-client-modules-6.8.0-35-generic` for Ubuntu 24.04, but a current Ubuntu 24.04
  guest runs kernel `6.8.0-147`. Lustre's kernel modules are tied to an exact kernel version, so the prebuilt
  package installs and then fails at `modprobe`. The Ubuntu path means building from `lustre-source` with
  module-assistant.
- the el9 repository looks like the prebuilt answer (`kmod-lustre-client`), and is not: it requires the
  patched kernel's symbols, and once that kernel is installed dnf reports that the module conflicts with
  `kernel-lustre`, which that kernel provides. The modules come from `lustre-client-dkms` instead.

So both paths compile exactly the same source. The clients are el9 so that one kernel and one release serve
the whole filesystem, and the module build happens once per client against the kernel that runs.

Two other things that were discovered by failing: `dkms` comes from EPEL and `libyaml-devel` from CRB, and
at 1 GiB the guests cannot cache the metadata (`dnf makecache` is OOM-killed, which reads like a network
fault); both clients run at 2 GiB. And after the build, `depmod -a` is what makes `modprobe lustre` find a
module DKMS already reports as installed.

## The filesystem is on its own devices

The MDT and the OST are each a dedicated virtio disk on the pool (`/dev/sdc`, 5 GiB; `/dev/sdb`, 10 GiB),
formatted with `mkfs.lustre`. The filesystem is not a file inside the server's system disk, and the OST
device is never touched by cloud-init.

## What the two clients demonstrate

Written by 131, read by 132: 231037 bytes, sha256 `5c5090d7…` on both.
Written by 132, read by 131: 1048576 bytes, sha256 `9ad66ed8…` on both.

`lfs df` from a client reports both targets served by the third guest:

    lab-MDT0000_UUID          2.8G      1.6M      2.5G   1%  /mnt/lustre[MDT:0]
    lab-OST0000_UUID          9.2G      1.6M      8.7G   1%  /mnt/lustre[OST:0]

A trap from this test, recorded because it looked like a pass: the reverse direction was first run without
`sudo` and produced an empty file, whose sha256 then matched on both clients. Two agreeing hashes of the
empty string prove nothing.

## What is not here

No failover or high availability: one MGS, one MDS, one OSS. Killing the server takes the filesystem down,
and that was not tested because it is not in doubt. No multi-OST striping, no quotas, no HSM, no InfiniBand
(the transport is TCP on `vmbr0`, and the host has no mlx5, which lives inside VM 102).

## The CSI driver, evaluated

`docs/lustre-csi.md` records the evaluation the plan asked for: the HPE Lustre CSI driver works for static
PV/PVC access to this filesystem, verified by a pod whose bytes were read back identically from the other
client. It is not installed on the adopted cluster, and the two reasons are in that document: the cluster runs
v1.36.5 and the driver's matrix is v1.29-v1.34, and the driver needs a Lustre client on the node while
`AGENTS.md` §6 keeps its hands off VMs 100-102. `platform/k8s/lustre-csi/` holds the manifests it ran from,
with every image pinned by digest.
