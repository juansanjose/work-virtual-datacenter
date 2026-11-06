# Recovery from the stopped labs (Phase 1B)

Method: `bin/inspect-stopped-vm-disk.sh <vmid> <outdir>`. It takes a point-in-time
zfs snapshot of the VM's zvol, clones it read-only, identifies the root
filesystem **by content** (`etc/` + `usr/` + `var/`), copies an allowlist of
configuration, prints an md5 fingerprint for every credential-shaped file it
finds (without copying it), and then unmounts and destroys the clone.

**No VM was started during this original configuration recovery.** The plan's recovery step does not require powering on a lab:
8 GiB of RAM stays free, and the VMs remain in their recorded stopped state, which
keeps their disposition open.

| VMID | Name | What was actually on the disk | Disposition |
|---|---|---|---|
| 110 | kovn-cp1 | 12 k3s server manifests (`coredns`, `ccm`, `local-storage`, `metrics-server`, `runtimes`, `rolebindings`), netplan, plus the kube-ovn CNI **binary** at `opt/cni/bin/kube-ovn` (not copied: binaries do not belong in git) | reusable as the lab cluster's baseline manifests |
| 111 | kovn-w1 | (agent node; no server-side config present) | retire after replacement verified |
| 112 | kovn-w2 | (agent node; no server-side config present) | retire after replacement verified |
| 113 | kovn-tor | **`/etc/frr/frr.conf`**, FRR 9.1: AS 65100, peers 192.168.1.110-112 remote-as 65001, `no bgp ebgp-requires-policy` | adopted: this is the lab's working ToR configuration |
| 120 | kd-cp1 | 13 k3s server manifests, including `gateway-api-crd.yaml` (not present on the kube-ovn lab) | reusable as the DRA/KubeVirt lab baseline |
| 121 | kd-w1 | netplan + k3s agent keys only; the VFIO NIC (`0000:19:00.1`) is a Proxmox-level passthrough | retire after the DRA exercise is re-homed |
| 122 | kd-w2 | netplan + k3s agent keys only | retire after replacement verified |

Credentials found but deliberately not copied (fingerprints only, so the
disposition is recorded without moving secrets into a repository):
`etc/rancher/k3s/k3s.yaml` on 110 and 120, and the k3s agent `client-*.key` /
`serving-kubelet.key` files on each node. Kubeconfigs for both labs already exist
on the host at `/root/.kube/kovn-lab.yaml` and `/root/.kube/kd-lab.yaml`.

## The kd-* lab's interesting assets are not on the VM disks

They are in `/root/work/lab/dra-kubevirt/` on this host (`vfio-e2e.yaml`,
`install-vfio.yaml`, `run-e2e.sh`), which is already version-controlled in the
`work-lab` repo. Nothing DRA-specific had to be recovered from the disks, and
that is worth knowing before anyone powers a VM on "to get the lab back".

## Final disposition

All seven VMs were retired on 2026-11-06 after independent archive verification. The recovered files and source experiments remain. See [retirement](retirement.md) for exact backup locations, the restore test and audit commands.
