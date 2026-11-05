# Per-project migration and adoption map

Phase 1A asks for one row per project before anything moves: where it lives now, its revision, what is
running, where its data and secrets are, how it gets adopted (not redeployed), how adoption is
verified, and what its retirement status is. Uncommitted and untracked work is called out, because it
is the part a clone or an archive loses.

Adopted means "the running object stays; only its desired configuration is captured here". Nothing in
this document was moved or reinstalled during inventory.

## Source repositories on servidor

| Project | Path | Revision | Working tree |
|---|---|---|---|
| virtual datacenter (this repo) | `/root/work/virtual-datacenter` | `3c2fffc` | clean |
| kube-ovn | `/root/work/kube-ovn` | `f74e28426` | clean |
| DRA / Dranet experiments | `/root/work/dranet` | `79f2a7f` | clean |
| lab ideas and earlier experiments | `/root/work/ideas` | `fee11ed` | clean |
| H100 blog material | `/root/work/h100-blog` | `2572ad7` | clean |

`netlab` is installed as a Python package/toolchain rather than a checked-out repo; its version is
pinned in `versions.yaml`.

## Running releases in the adopted cluster (not to be reinstalled)

| Release | Namespace | Chart | App | Adopted | Verification |
|---|---|---|---|---|---|
| `cert-manager` | `cert-manager` | cert-manager-v1.21.3 | v1.21.3 | in place, revision 1 | `kubectl -n cert-manager get pods`; certificates Issued |
| `gpu-operator-1782691915` | `gpu-operator` | gpu-operator-v26.3.3 | v26.3.3 | in place, revision 2 | `nvidia-cuda-validator` Completed on the T4; `nvidia.com/gpu: 1` advertised |
| `slurm-operator` | `slinky` | slurm-operator-1.2.4 | 1.2.4 | in place, revision 1 | operator and webhook Running |
| `slurm` | `slurm` | slurm-1.2.4 | 26.05 | in place, revision 1 | controller 2/2, REST API Running, CPU NodeSet idle |
| `nfs-provisioner` | `nfs-provisioner` | nfs-subdir-external-provisioner-4.0.18 | 4.0.2 | installed during adoption (was absent) | `make verify-storage` 16/16 |

The first four were running before this project adopted the cluster. The fifth is the storage layer
this project added; it did not exist in the adopted baseline.

Machine-readable release identities (name, namespace, chart, revision, verification command) live in
`platform/releases.yaml`, and each adopted release's captured values are beside it under
`platform/<project>/values.yaml`. Use those identities to `helm upgrade` an existing release: the
GPU Operator's release name carries a suffix, so an install with the chart's default name would create
a second operator instead of upgrading the running one.

## Stopped labs (VM-level, see `inventory/retirement.yaml`)

| Lab | VMs | State | Unique data | Adoption method | Retirement status |
|---|---|---|---|---|---|
| kube-ovn lab | 110 kovn-cp1, 111 kovn-w1, 112 kovn-w2, 113 kovn-tor | stopped | kubeconfig `/root/.kube/kovn-lab.yaml`; CNI configuration in `/root/work/kube-ovn` | configuration recovered into this repo; VMs kept as fallback | archive; delete-after-validation |
| DRA / KubeVirt lab | 120 kd-cp1, 121 kd-w1, 122 kd-w2 | stopped | experiment record in `/root/work/ideas/infiniband/experiments/dra-k8s/`; kubeconfig `/root/.kube/kd-lab.yaml`; VM 121 claims hostpci `0000:19:00.1` | migrate the experiment record into this repo's evidence; VMs kept until that lands | migrate; delete-after-validation |

Both labs' repositories are clean, so there is no uncommitted work to rescue before retirement. The
kubeconfigs are the one asset that lives only on this host.

## Secrets and data that must not enter git

## Repositories the plan names that do not exist on this host

Phase 0 asks for the repositories for networking, kube-ovn, DRA/KubeVirt, Slinky/Slurm, GPU Operator,
cert-manager, Hedgehog and ATLAHS to be inventoried. The first seven are covered above: the networking work
lives inside this repository (`network/netlab/`, `network/lab/`), and the adopted releases are in-cluster
rather than checked out. Two of them are **not present anywhere on this host**:

    $ find /root /srv /opt /home -maxdepth 5 -iname '*hedgehog*' -o -maxdepth 5 -iname '*atlahs*'
    (no output)

That is the finding, not an omission. There is nothing to inventory for either, which also means neither has
ever been run here and no claim in this repository depends on them. A profile that needs Hedgehog's VLAB or
ATLAHS starts by obtaining the source and pinning the revision, which is what the `to_verify` entries in
`versions.yaml` record.

## Secrets to exclude, and what was excluded

| Asset | Location | Handling |
|---|---|---|
| webhook HMAC secret | `/srv/vdc/webhook-secret` | stays outside the repository; referenced by path only |
| Slurm JWT keys | `slurm` namespace secrets `slurm-auth-jwt`, `slurm-auth-slurm` | Helm-managed; never copied into git |
| NFS export configuration | `platform/host/nfs-export.sh` (parameters only) | no credentials in the file |
| Cluster kubeconfigs | `/root/kube/existing-cluster.conf`, `/root/.kube/*.yaml` | operator-owned paths; not committed |

## What is deliberately not covered

- **The GPU Operator release was not reinstalled or upgraded.** It is captured as an adopted release;
  its desired configuration is not yet exported into `platform/gpu-operator/` (Phase 1A step 2).
- **Slurm accounting storage is `none`.** No accounting database exists to migrate; recorded here so a
  later phase does not assume one is missing by accident.
- **The stopped labs' disks have no backup yet.** Retirement is deferred precisely because of this;
  archiving the disks is a prerequisite before any delete.
