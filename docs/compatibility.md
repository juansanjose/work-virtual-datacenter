# Compatibility: what is tested here, what is pinned, what is unresolved

The plan asks for one document holding component, version, upstream source, dependencies, the tested
combination and the outstanding gate. This is it. The rule it follows is the repo's: a row says **tested
here** only when something in `docs/evidence/` shows it working, and everything else says what it is.

Three states, and the difference matters more than any single version:

- **tested here**: it was run against this host or this cluster and the evidence file is named.
- **pinned, not installed**: the version and its source are recorded, nothing here has executed it.
- **unresolved**: no version is claimed, because inventing one is what the plan was written to stop.

## Components deployed or evaluated here (historical results; see docs/claims-audit.md for current state)

| component | version | source | depends on | state |
|---|---|---|---|---|
| Proxmox VE | 9.2.3, kernel 7.0.12-1-pve | the host itself | nothing | tested here (`docs/inventory.md`) |
| Docker | 29.9.2 | distribution package | nothing | tested here |
| containerlab | 0.82.0 | `get.containerlab.dev` | docker | tested here (four fabrics deployed) |
| netlab | 26.10 + ansible-core 2.22 | a venv at `/root/.venvs/netlab` | python 3.13, `community.docker` | tested here (Fabric A and B) |
| SONiC VS | branch 202511, build 1265953 | SoniC Azure pipeline artifact, no registry | docker, containerlab | tested here (see below) |
| FRR | 10.2.1 (`quay.io/frrouting/frr:10.2.1`, pinned by digest) | quay.io | containerlab | tested here (reference pairing) |
| Kubernetes (adopted) | control plane **v1.36.5**, workers **v1.36.2** | the cluster in VMs 100-102 | calico | tested here |
| cert-manager | v1.21.3 | existing release, adopted | nothing | tested here (untouched) |
| GPU Operator | v26.3.3 | existing release, adopted | T4 driver | tested here |
| Slinky / Slurm | operator 1.2.4, slurm 26.05 | existing release, adopted | nothing | tested here (`cpu-workers`, a real `srun`) |
| Hedgehog native controller/API | v0.144.1, pinned Helm archives and controller image digest | upstream GHCR charts | existing Kubernetes + cert-manager | tested here (initialization, VPC persistence, admission refusal); no switch dataplane |
| KubeVirt | v1.9.1 | upstream release manifests | nested virtualization | tested here (a guest booted) |
| KubeRay | operator in `default` | upstream release | nothing | tested here (Ray Serve backend) |
| vLLM | `vllm/vllm-openai`, pinned by manifest digest | Docker Hub | the T4 | tested here (serving, with measured latency) |
| Temporal | CLI 1.10.0 / server 1.32.2, file-backed SQLite | upstream release | `/srv/vdc` | tested here (durability, restart) |
| NATS | 2.15.2 + CLI 0.5.1, JetStream | upstream releases | `/srv/vdc/nats` | tested here (no-replay proof) |
| NetBox / Nautobot | NetBox v4.7.4, Nautobot 3.2.8, each pinned by digest | upstream images | Postgres, Redis, `proxmox-nfs` | tested here (both readers, agreement 9/9) |
| Peering Manager | v1.11.1 | upstream image | Postgres, Redis | tested here (read as authored session data) |
| nfs-subdir-external-provisioner | chart 4.0.18, app 4.0.2 | `registry.k8s.io` | NFS from the Proxmox host | tested here (the `proxmox-nfs` class) |
| Lustre | 2.17.0, el9.7 | Whamcloud trees | a patched kernel, dedicated disks | tested here (server, two clients, CSI) |
| Lustre CSI driver | `HewlettPackard/lustre-csi-driver` v0.1.13, pinned by digest | GHCR | a Lustre client on the node, K8s v1.29-v1.34 | tested here on k3s v1.34.13 |
| k3s (lab) | v1.34.13+k3s1, checksum verified | upstream release | nothing | tested here (the CSI evaluation cluster) |
| Go | 1.27.3 | go.dev, checksum verified | nothing | tested here (the engine) |

## The topics the plan named

### SONiC image availability

There is no registry to pull from. `sonicdev-microsoft.azurecr.io/docker-sonic-vs` does not resolve
anonymously, `docker.io/docker-sonic-vs` does not exist, and the `ghcr.io/sonic-net/...` path is denied. The
image is a **build artifact of the SONiC Azure pipeline**:

    https://sonic-build.azurewebsites.net/api/sonic/artifacts?branchName=202511&platform=vs&target=target%2Fdocker-sonic-vs.gz

Pinned by branch `202511`, build `1265953`, commit `1354e0ce4`, 210834743 bytes gzipped to 1108329441, id
`sha256:cb335717606b1ff3bb312be5ece2031acd8dc967e2c852b0d164d93433d6fa8f` (the loaded id, verified from inside
the image with `/etc/sonic/sonic_version.yml`, not from the file name). FRR 10.4.1 inside. The build's own
`show version` crashes with `KeyError: 'debian_version'`; read the YAML instead. Four fabrics of these nodes
have run on this host, so availability is the pipeline's, not a mirror's.

### netlab module coverage

netlab 26.10 reports the `sonic` device as **minimal**, and its container path is what is used here: no
Ansible in the deploy, configuration run through `docker exec`. Coverage as experienced: the `bgp` module
configures a SONiC node correctly (two nodes, eBGP, RIB asserted). The SONiC nodes' **VXLAN overlay is not a
netlab module here**: the EVPN/VXLAN check builds it with `ip link` on the node's kernel netdevs and
configures FRR directly, because that is where the dataplane forwards on this image. netlab also allows one
lab per host and hardcodes `netlab_mgmt` 192.168.121.0/24, so Fabric B's entrypoint rewrites two facts in the
generated `clab.yml`.

### kube-ovn and KubeVirt networking

**kube-ovn** is not running here. Its lab (VMs 110-113) is stopped and archived, and the configuration lives
in `/root/work/kube-ovn`. What was learned and pinned: the release-1.16 chart must be paired with the
**v1.16.15** image (`v1.17.0` chart plus image fails on `--cert-manager-issuer-name`), and the BGP speaker
stays silent until the Subnet carries `ovn.kubernetes.io/bgp=true`. Recorded as a tested combination, not as
a deployment in this repo.

**KubeVirt networking** is tested: v1.9.1 on the adopted cluster, a guest (`bm-01`) that reached `Running`
with `virt-launcher 2/2` and an address out of the cluster's pod CIDR (`10.233.103.151`), so guests use the
pod network rather than a second network definition. `runStrategy: Manual` is the mode a BMC-controlled guest
needs: `Halted` silently overrides a start request while the tool reports success.

### Nested virtualization

Tested before anything was installed: `/dev/kvm` present and `vmx`/`svm` reported on both workers, so KubeVirt
guests run accelerated rather than emulated. This is the gate that decides whether a virtual bare-metal track
is possible at all, and it passed on this hardware.

### Redfish backend

**Neither evaluated broker provided a working KubeVirt power-on path at the tested revisions.** This is not a survey of every maintained broker. Evaluated: `sushy-tools` 2.2.0 ships only `libvirt`
and `fake` drivers, and `ksushy` (inside `kcli`, not on PyPI) speaks Redfish 1.5.0 correctly (basic auth
401/200, stable Id/UUID, `PowerState`, `ComputerSystem.Reset`) but **returns 204 to a power-on while the guest
stays Off**: `kcli`'s kubevirt `start()` sets `runStrategy=Always` through `kubectl replace`, hits a
`resourceVersion` conflict, and reports success anyway. A client reading 204 believes the host powered on,
which is worse than a refusal, because a refusal gets retried. The plan's decision follows: a minimal Redfish
service in Go over KubeVirt's own API.

### Kubernetes DRA, runtime and NRI

- **DRA is served by the adopted cluster**: `kubectl api-resources` lists `resource.k8s.io/v1`
  (`deviceclasses`, `resourceclaims`, `resourceclaimtemplates`, `resourceslices`). So DRANET and GPU-DRA work
  can target this cluster rather than needing a new one, and that is what retired the separate DRA lab.
- **Runtime, measured rather than read from NodeInfo.** `containerd --version` on all three nodes reports
  **v2.3.1** (`github.com/containerd/containerd/v2`), and `containerd config dump` shows
  `enable_cdi = true` with `cdi_spec_dirs = ['/etc/cdi', '/var/run/cdi']`; the GPU node also carries the
  `nvidia-cdi` runtime class the GPU Operator installed.
- **NRI is measured, and it is on.** All three nodes configure `[plugins.'io.containerd.nri.v1.nri']` with
  `disable = false` and `socket_path = '/var/run/nri/nri.sock'`, and containerd's own journal on a node records
  `created NRI interface`, `Registered namespace "k8s.io" with NRI`, `Synchronizing NRI (plugin) with current
  runtime state`. containerd v2.3.1 calls its own NRI integration "experimental" in that same log line, which
  is recorded as it appears. The socket is absent at rest because no NRI plugin has registered yet.
- **DRANET's requirements are therefore satisfied here** (pinned at v1.5.0, commit `d0a3f5a6`, Apache-2.0):
  DRA at `resource.k8s.io/v1` on a release where it is stable, and NRI live in the runtime. Its own
  `enable-nri` init container, which on containerd 1.7 would append the NRI block and **restart containerd**
  through `nsenter`, is a no-op on this cluster because that block is already present. DRANET is not installed:
  a DaemonSet that reconfigures pod networking through NRI on a cluster in use is a change to that cluster.
  Measurements: `docs/evidence/vdc-dranet.txt`.

### Lustre kernel support

The combination was resolved from upstream's own trees before anything was installed, and then built:
**servers on Enterprise Linux 9, clients on el9 as well**, both on Whamcloud's patched kernel
`5.14.0-611.13.1_lustre.el9`, because in this release the server build (with its patched kernel) exists only
for el9 and Ubuntu 24.04 is client-only. Two traps that decide the outcome:

- the prebuilt `kmod-lustre-client` requires the patched kernel's symbols and then conflicts with
  `kernel-lustre`, which that kernel provides, so the modules come from `lustre-client-dkms` (6m41s, 309
  objects, two vCPUs);
- upstream's Ubuntu client modules are built for kernel `6.8.0-35` while a current Ubuntu 24.04 guest runs
  `6.8.0-147`, so that path compiles from source too.

The CSI driver needs the **host kernel** to have Lustre client capabilities (its image supplies only
`mount.lustre`), and its matrix is Kubernetes **v1.29-v1.34**, so it was evaluated on k3s v1.34.13 rather than
on the cluster at v1.36.5.

### T4 serving support

Tested: `k8s-w1` advertises `nvidia.com/gpu: 1`, and vLLM serves real completions on it through a
`Service`, with a measured workload (p50 112 ms at concurrency 1, p95 176 ms; p50 200 ms, p95 201 ms at
concurrency 4; 19.95 req/s) and an objective graded by the controller rather than by the tool that measured
it. A second backend (Ray Serve through KubeRay) satisfies the same contract. Not claimed: anything
cross-node, multi-GPU placement or fleet utilisation, since there is exactly one usable GPU.

The T4 is **Turing**, which decides two of the plan's later tracks: **Dynamo's** published matrix lists
Ampere, Ada, Hopper and Blackwell, so on this hardware it is experimental only, and a **fake** GPU operator is
a simulation profile, never evidence about the real one.

## Pinned, not installed

These have a version and a source on record and have never been executed here:

| component | pinned to | why it is not running |
|---|---|---|
| NICo (Infra Controller) | v2.4.0-rc.5 | its dev stack is a kind cluster plus cert-manager, PostgreSQL, Vault, Temporal, Keycloak, Core, REST, a site agent and Machine-a-Tron; the RAM is not free (`docs/operator-ownership.md`) |
| BRAVE | a branch, because upstream publishes no release tags | needs VirtualBox, and VirtualBox on the Proxmox host is refused outright |
| Run:ai | 2.24 cluster services, ~10 cores / 20 GiB / 50 GB | RAM, budgeted separately |
| NVCF | ~16 vCPU / 64 GiB staging sizing | RAM, budgeted separately |
| Hedgehog VLAB | ~19 GiB RAM / 22 vCPU / 240 GB documented | RAM, budgeted separately |
| Metal3 / Ironic | evaluation candidate | not started; the Redfish gap above is part of the reason |
| ATLAHS | `fb51a99f908e550318056ebb3e084f3d2fff55bd`, 17 direct / 25 recursive submodules | image/components built; quick-test reproduction still pending |
| kube-ovn | release-1.16 chart + v1.16.15 image | the lab is retired; nothing in this repo claims a kube-ovn deployment |

## Owned resources that make this a decision and not a list

Two things in this repo are easy to confuse and are recorded in `docs/operator-ownership.md`: there are
**two Temporal instances** (NICo's, in the profile that is not installed, and this repo's SQLite one, which
is), and every managed thing has exactly one owner. A compatibility row that does not say who owns the thing
it describes is how two components end up fighting over one resource.

## The honest edges

- The cluster runs **mixed patch levels** (v1.36.5 control plane, v1.36.2 workers). Nothing here has tested
  whether that matters, because nothing here needed to.
- `nfs-subdir-external-provisioner` is not a CSI driver and its `proxmox-nfs` class is a lab convenience, not
  a production storage decision.
- The adopted cluster uses an NFS provisioner, not CSI. Lustre CSI was evaluated on a separate lab k3s;
  that k3s is now stopped and disabled, and the driver is not installed on the adopted cluster.
