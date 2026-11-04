# Virtual bare metal: KubeVirt guests and the Redfish question

Phase 5 asks for hosts that can be driven the way real hardware is: a management interface that reports
inventory and can power a server on, off and into another boot device. This page records what exists, the
Redfish evaluation the plan asked for, and what is next.

```bash
kubectl apply -f platform/k8s/virtual-baremetal/guest-bm-01.yaml
kubectl -n virtual-baremetal get vm,vmi
```

## What is running

- **Nested virtualization works.** Both workers expose `/dev/kvm` with `vmx|svm` in `/proc/cpuinfo`, so
  guests run accelerated rather than emulated. This is the wall this phase usually hits, and it was
  checked before anything was installed.
- **KubeVirt v1.9.1**, installed from the pinned release manifests: `phase Deployed`, `Available=True`,
  all `virt-*` pods running including `virt-handler` on both workers.
- **One guest, `bm-01`** (`platform/k8s/virtual-baremetal/guest-bm-01.yaml`): 1 vCPU, 512Mi, a cirros
  containerDisk pinned by digest, its own boot disk. It was started once to prove the image and the KVM
  path (`VMI Running`, `virt-launcher 2/2`, ip `10.233.103.151` on `k8s-w1`) and stopped again.

Two settings in that manifest are load-bearing:

- **`runStrategy: Manual`**, not `Halted`. `Halted` silently overrides a start request: the VM stays down
  while the caller is told the start succeeded. `Manual` is the mode a BMC-controlled host needs.
- **`rng: {}`** and `machine: q35`, because a guest with no entropy device hangs at boot under some
  images, and the failure looks like a disk problem.

## The Redfish evaluation (plan item 2)

The plan asks to evaluate a Redfish implementation with a documented KubeVirt backend, preferring kcli's
ksushy, and to verify the chosen release's API before choosing it. That was done, and the answer is **no**:

| candidate | verdict |
|---|---|
| **sushy-tools 2.2.0** | ships only the `libvirt` and `fake` drivers (entry points `sushy-emulator`, `sushy-static`; driver picked by `SUSHY_EMULATOR_LIBVIRT_URI`). No KubeVirt backend. |
| **ksushy** (inside kcli, not a PyPI package) | speaks Redfish correctly and is auth'd, but its power action changes nothing while returning `204`. Not adopted. |

What ksushy did right, measured against the real guest:

- service root reports `RedfishVersion 1.5.0` with `Systems` and `Managers`
- basic auth enforced: `GET /redfish/v1/Systems` → **401** without credentials, **200** with
- the guest appears with a **stable Id/UUID** across reads
- inventory carries `PowerState`, `Status.Health`, `Boot` override targets `[Pxe, Cd, Hdd]`, and the
  `ComputerSystem.Reset` action with its allowable `ResetType`s
- TLS only, with a baked-in fake certificate, and no Redfish session service

What killed it:

- `POST .../ComputerSystem.Reset {"ResetType":"On"}` returned **204** and the guest stayed **Off**.
  kcli's kubevirt `start()` sets `spec.runStrategy=Always` through a `kubectl replace`, hits a
  `resourceVersion` conflict, and returns `{"result": "success"}` regardless. ksushy's handler catches only
  `subprocess.CalledProcessError`, so the failure never reaches the response.
- The same replace done properly, on the same cluster, works: `kubectl replace -f` with a current
  `resourceVersion` is accepted. The fault is kcli's, not KubeVirt's.
- A Redfish client therefore reads `204` and believes the host powered on. That is worse than a refusal,
  because a refusal gets retried.

The evidence is in `docs/evidence/virtual-baremetal-kubevirt.txt`.

## What this means for the next step

Plan item 4 covers exactly this case: *if no maintained backend meets the contract, implement a minimal
adapter to KubeVirt's API and clearly document unsupported Redfish actions.*

So the next piece is a small Redfish service in Go, in this repository, that:

- serves `/redfish/v1`, `/redfish/v1/Systems`, `/redfish/v1/Systems/<id>` with inventory that comes from
  the KubeVirt API, not from a cache that can drift
- answers `ComputerSystem.Reset` by calling KubeVirt's own `start`/`stop`/`restart` subresources, and
  **verifies the guest changed** before answering, because that verification is the thing ksushy lacked
- enforces authentication, and documents which Redfish actions it does not implement (virtual media,
  BIOS settings, boot-source override beyond disk order) rather than pretending
- keeps a stable identity for each host, so a restart of the adapter does not look like new hardware

That last point is the acceptance criterion the plan sets for the adapter, and it is the one ksushy would
have passed: identity is stable, power is not.