# Code and claim audit — 2026-11-06

This is a scoped audit of the implemented code, executable checks, current lab state and prominent
README/status/inventory claims. Historical evidence files were preserved. A past acceptance pass is
not a claim that the corresponding workload is currently deployed or that every failure mode works.

## Corrections made

| Finding | Correction |
|---|---|
| Nested recovery SSH could consume an audit script supplied on standard input | Use `ssh -n` for the fixed remote recovery command |
| `make verify-all` only ran the FRR reference check | It now runs FRR, Fabric A and VM/node/headroom checks; help explicitly calls this the read-only baseline, not every acceptance drill |
| SONiC supervisor lists bgpd STOPPED while watchfrr runs the working daemon; the readiness scripts waited on supervisor/count thresholds | Probe the actual bgpd process and FRR CLI (plus port netdevs for deployment); the BGP verifier also fails when its readiness deadline expires |
| Manifest artifact hashes could be short/malformed, causing slices in error messages to panic | Validate artifact hash length/hex, nonempty device/path and unique device names when loading; malformed change hashes return errors |
| A provenance-backed change could append commands or substitute commands for hashed configuration | Require inline reviewed configuration with no extra commands for artifact-backed steps; hand-written changes without provenance retain their existing path |
| A manifest device absent from inventory generated a step without inventory-derived session assertions | Refuse the unknown device during change generation |
| ATLAHS continued after wrong pins or a failed component build; it ignored uninitialized/conflicted submodules | Stop before simulation on those failures; inspect all recursive submodule states |
| ATLAHS used recent mtimes as proof of conversion, contradicting upstream's cached-workload reuse | Require nonempty available GOAL/binary artifacts, explicitly allow caches, and retain the checks for executed backend commands; this does not independently validate trace contents |
| CSI teardown could lose its kubeconfig despite a failed SSH stop, and could report success after object cleanup failed | Preserve kubeconfig on an unverified stop; return failures from deletion/query/remaining-pod checks; bound object deletion waits |
| Acceptance service probes used a substring match for `active` | Use an exact match, so `inactive` cannot match |
| Active Lustre VMs 130–132 appeared as unclassified in retirement checks | Inventory them as active experiments, validate their names in the audit, and keep them outside retirement candidates |
| Gates, version/inventory entries and runbooks contradicted implemented features | Correct NetBox/Nautobot/Fabric B, NFS storage, Python SSH adapter, VM102 sizing, ATLAHS pin/base digest/submodule counts and the current Lustre mount state |
| Compatibility text claimed no maintained Redfish broker works | Restrict the claim to the two evaluated brokers and tested revisions |

## What was checked

- Complete Go package tests and `go vet` on the R640, with limited build parallelism and a Go GC memory target.
  New regressions cover malformed manifests/hashes, unknown artifact devices and commands outside reviewed config.
- Local mock regressions for ATLAHS pin/submodule refusals and cached workloads, CSI failed-stop recovery,
  and SONiC readiness despite a stopped supervisor entry. These test shell behavior, not actual simulation or CSI teardown.
- Shell syntax (50 scripts), Python parsing (18 files), versions/inventory YAML parsing and local Markdown
  links. Local regression output is in `docs/evidence/claims-audit-local.txt`.
- Live FRR/Fabric A sessions, routes and traffic; VM102 sizing and all adopted nodes; artifact staleness/drift;
  retirement archive; Fabric B underlay sessions and cross-leaf traffic; Kubernetes pod readiness, storage class,
  VM objects and VDC service state. See captured command output in `docs/evidence/claims-audit-live.txt`.
- The retirement check's “untouched” label was narrowed to what it measures: the adopted VMs are running.
  It does not prove that their configuration has never changed.
- During the first audit, readiness waited on the wrong process model, the retirement inventory lacked the
  three active Lustre VMs, and the ad hoc Fabric B probe assumed the wrong JSON envelope and omitted the loopback source address. The scripts,
  inventory and probe were corrected and the checks rerun. The final output is recorded above; the standalone
  corrected baseline is also in `docs/evidence/claims-audit-baseline.txt`.
- The full capture caught the VM102 feature-discovery pod temporarily failing to reach the Kubernetes
  Service IP after reboot. It recovered as networking converged; the appended follow-up checks every
  non-completed pod Ready, without changing GPU Operator or Calico configuration.

## Current state and limits

The adopted nodes are Ready; VM102 now has 24 GiB. Host headroom is a fluctuating snapshot,
not a guaranteed allocation budget. The initial 32 GiB recovery size left only 7.5 GiB during simulation. The bounded simulator reached about 7.5 GiB RSS during this audit;
the reserve guard correctly failed under that load. VM102 was gracefully stopped, resized to 24 GiB,
and restarted. Its workload had used about 1.2 GiB with approximately 7 GiB declared pod memory limits.
This frees another 8 GiB; the guard remains at 8 GiB. Do not add work while it fails. Running configurations match intended Fabric A configuration.
The renderer reports device artifacts current but the manifest's inventory-byte metadata needs refreshing;
its inventory data hash agrees. This advisory is not a config drift and does not justify changing devices.

Lustre's server has MDT/OST mounts and client 131 mounts `/mnt/lustre`. Client 132 is unmounted after
CSI teardown; its k3s is inactive and disabled. The CSI evaluation was completed historically, not left running.
ATLAHS has 17 direct / 25 recursive submodule entries. It was running during the Lustre probe,
then Docker reported a container OOM kill at its 8 GiB cap despite upstream returning zero.
The attempt also hit a shell parse error after its executing script was overwritten during this audit;
the current script passes syntax/regression checks. This attempt is failed, not reproduced.
The wrapper now checks Docker's OOM state before accepting a zero exit. Do not overwrite executing
long-running scripts; use a separate checkout for future changes. Raw outcome and final headroom are in
`docs/evidence/claims-audit-atlahs-failure.txt`; no simulator rerun was started.

`mlx5-sriov-vfs.service` still fails: it targets the host T4 PCI address rather than the passed-through
ConnectX-5. This audit did not change NIC ownership or enable SR-IOV. See `docs/vm102-recovery.md`.

The complete fault-injection, GPU inference/latency, Redfish power-cycle, RDMA and CSI acceptance suites
were not rerun. Their evidence remains historical. No claim here establishes production readiness,
long-term peak-load stability, current inference throughput or hardware RDMA correctness. External upstream
support matrices and release availability were not re-researched in this code/lab audit.

The tested VDC binary was rebuilt with limited build parallelism and the Temporal worker,
inference controller and Redfish service restarted. Their post-deployment checks are captured in
`docs/evidence/claims-audit-deploy.txt`. No device rollout was made to test refusal paths.
