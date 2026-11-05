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

## The adapter, and what it proves

`internal/redfish` serves Redfish over KubeVirt's own API; `platform/systemd/vdc-redfish.service` runs it on
`:9100` with credentials from the Proxmox pool. Three rules, each a direct answer to a way the evaluated
implementations failed:

1. **Every state-changing request is verified before it is answered.** `SetPower` patches `runStrategy` and
   then waits for the guest to reach the requested state; if it does not, the HTTP answer is a 500 naming the
   state it observed. A 204 that hides a failure is the ksushy failure.
2. **The system UUID is the VirtualMachine's UID**, so restarting the adapter is not new hardware.
3. **What is not implemented is refused by name**, 501 with a message: PXE boot, BIOS settings, virtual media.
   Boot selection is implemented as the disk boot order, which is what KubeVirt actually has.

`tests/acceptance/virtual-baremetal/redfish.sh`, **18 checks, 0 failures**
(`docs/evidence/virtual-baremetal-redfish.txt`):

| claim | evidence |
|---|---|
| authenticated inventory | 401 without credentials, 200 with; `bm-01` with a UUID and `PowerState` |
| a Redfish power-on changes the guest | response `PowerState: On`, immediate re-read `On`, and **KubeVirt agrees: VMI Running** |
| boot selection | override to `Hdd` accepted and reported back; `Pxe` refused with 501 rather than silently ignored |
| unimplemented actions say so | BIOS 501, virtual media insert 501 |
| identity survives a restart | the UUID is identical after `systemctl restart`, and the guest is still On |
| power-off | response `Off`, re-read `Off`, **no VMI left** |

Twenty unit tests pin the same properties with fakes, including the one that matters most: a power action that
did not take effect returns 500, never 200. They also caught two bugs before a client could: `BootOverride`
without JSON tags (a PATCH decoded to empty strings and "succeeded"), and a merge patch sent as `"merge"`
instead of `types.MergePatchType`, which a real API server rejects.

## What is next in this phase

The host lifecycle the plan specifies (`discovered -> provisioning -> validating -> ready -> draining ->
repairing -> ready`, with quarantine and decommission branches, persistent state, versioned transitions and
health checks that gate readiness). The adapter gives that model something real to drive: it can power a host
on, verify it came up, and take it down again.

## The host lifecycle (plan item 5)

`internal/hostlifecycle` models the life the plan specifies: `discovered -> provisioning -> validating ->
ready -> draining -> repairing -> ready`, with `quarantined` and `decommissioned` branches. `vdc host
add|list|get|transition|health` is its operator surface.

Three properties, each chosen because of a way this goes wrong in practice:

- **State is persisted outside the process** (`/srv/vdc/virtual-baremetal/hosts.json`, written
  temp-file-then-rename). A restart does not forget that a host is draining or quarantined, and a crash
  during a write cannot leave a half-parsed history.
- **Every transition is versioned**, and a caller may pass the version it read. If the host moved on, the
  transition is refused with `the host has moved on: expected version 1, it is at 4` rather than silently
  overwriting somebody else's decision.
- **Entering `ready` requires a health check to pass.** A caller cannot assert readiness; it can only ask.
  A failed check quarantines the host and records the reason, and the CLI exits **3** so a script can tell a
  health refusal from a bad argument (2) or a cluster problem (1).

The machine drives the guest through the Redfish adapter's own KubeVirt backend (`*KubeVirt` satisfies the
`Driver` interface directly), so the BMC view and the lifecycle view cannot disagree about whether a host is
powered on. Transitions have effects: validation powers on, repair powers off first, decommission powers off.

`tests/acceptance/virtual-baremetal/lifecycle.sh`, **22 checks, 0 failures**
(`docs/evidence/virtual-baremetal-lifecycle.txt`), including the plan's two acceptance clauses:

- **failed health validation prevents readiness**: the guest is stopped underneath the lifecycle while the
  host is `draining`, and the request to return to `ready` is answered by quarantine with the reason
  (`the guest is not powered on`), exit 3;
- **drain and repair return a healthy guest to service**: `draining` leaves the guest running (in-flight work
  can finish), `repairing` powers it off, `validating` powers it back on, and `ready` passes the health check.

What it does not do yet: draining is a decision, not a drain. Nothing cordons or evicts work from the guest,
because there is no workload on it. That changes when guests run Kubernetes workers (plan item 6), and the
drain belongs there.
