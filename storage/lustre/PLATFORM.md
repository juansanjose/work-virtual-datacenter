# Phase 7: Lustre, and the combination that is actually supported
#
# Plan item 1 asks for a supported kernel/server/client combination to be resolved BEFORE installation. This
# is that resolution, from the upstream download trees rather than from memory, and it decides where each
# piece runs.

upstream:
  releases_seen: [lustre-2.15.6, lustre-2.15.7, lustre-2.15.8, lustre-2.16.0, lustre-2.16.1, lustre-2.17.0]
  tree: https://downloads.whamcloud.com/public/lustre/

# The finding that decides the topology.
platform_matrix:
  "lustre-2.17.0/el9.7":
    client: "yum repository (RPMS, SRPMS, repodata)"
    server: "yum repository, including a patched kernel: kernel-5.14.0-611.13.1_lustre.el9"
  "lustre-2.16.1/el9.4":
    client: "yum repository"
    server: "yum repository"
  "lustre-2.17.0/ubuntu2404":
    client: "loose .deb packages, including lustre-client-modules-6.8.0-35-generic"
    server: "ABSENT"
  "lustre-2.16.1/ubuntu2404":
    client: "loose .deb packages"
    server: "ABSENT"

# Ubuntu 24.04 is a client platform upstream, and only a client platform. That is the whole reason the
# servers below are not Ubuntu guests, even though the adopted cluster's nodes are.
decision:
  release: lustre-2.17.0
  server_platform: "Enterprise Linux 9.7 guest (Rocky or Alma), installing Whamcloud's patched kernel and the lustre server packages from the el9.7 repository"
  client_platforms:
    - "Ubuntu 24.04 guest with the ubuntu2404 client .debs (lustre-client-modules-6.8.0-35-generic)"
    - "el9 guest from the same repository, if a client on the same distro as the server is wanted"
  transport: TCP first
  backend: "ldiskfs on a dedicated OST device, which is what the el9 server packages are built for; a ZFS-backed OSD is the alternative if a stock kernel is ever required"
  why_this_combination: >-
    A Lustre server needs a kernel the server modules were built against. Upstream publishes exactly one for
    this release, for el9, and publishes no server build for Ubuntu 24.04 at all. Choosing Ubuntu for the
    server would mean building the server from source, which is a different project's worth of work and not
    what this phase is about.

# How the plan's items map onto guests, which is also what keeps the servers' kernel requirement away from
# everything else.
topology:
  mgs_mds: "one guest, combined MGS/MDS: el9, 3 GiB, its own small system disk, the MDT on a dedicated device"
  oss: "the same guest in the smallest scenario (one combined MGS/MDS and one OSS is what the plan asks for first), with a second disk as the OST"
  clients: "two Ubuntu 24.04 guests, 1 GiB each, each with the client packages for its kernel"
  independence: >-
    every backing disk is a separate virtio device provisioned independently of Lustre, so the filesystem is
    something built on the disks rather than something the disks depend on (plan item 2, and an acceptance
    clause: backing volumes remain independent of the filesystem they host)
  resource_estimate: "about 5 GiB of guest memory in total (3 + 1 + 1), which is the difference between this phase and Phase 5A: NICo's stack does not fit in what is free, and this does"

# Kept from the plan, for the steps after the mount works.
rules:
  csi: >-
    only after two clients can mount and share the filesystem. The HPE CSI driver chart is available
    (hpe-storage/hpe-csi-driver 3.3.0), and its Kubernetes compatibility matrix has to be checked against
    v1.36.5 before it is installed. If CSI turns out to be unsuitable for a pre-created filesystem, the
    client mount is recorded as the lab's integration point instead of being papered over.
  tests_after_the_mount: "shared access, checksums, remount after a restart, disk exhaustion, server unavailability"
  rdma: "only after Phase 8 passes; TCP is the transport for this phase"