# VM102 recovery, 2026-11-06

**Audit refinement:** the initial recovery below used 32 GiB. As the bounded simulator grew,
host headroom fell to 7.5 GiB. VM102 was gracefully shut down and restarted with **24 GiB**
(`qm set 102 --memory 24576`). Current running VM ceilings total **92 GiB**, leaving about
33 GiB for the host and containers. The reserve check still requires 8 GiB available.
See `docs/claims-audit.md` and its final evidence; the sections below retain the initial incident history.

VM102 (k8s-w2) was killed by the **host** OOM killer on November 5 at 05:49:37 UTC.
The kernel records `global_oom`, `/qemu.slice/102.scope`, and a KVM victim with about
48 GiB anonymous RSS. The October 30 journal also records an OOM kill of this VM.
The November incident had LogGOPSim running with about 4.9 GiB RSS, but the evidence
does not establish a single triggering workload. There is no host swap.

## Applied fix

The owner requested VM recovery. The stopped VM's configuration was copied to
`/srv/vdc/recovery-20261106/102.conf.before`, its memory changed from 49152 to
32768 MiB with `qm set 102 --memory 32768`, and it was started with `qm start 102`.
Its disk, CPU and ConnectX-5 passthrough were preserved. VMs 100 and 101 were not restarted.

Before recovery, the pods assigned to k8s-w2 requested about 2.3 GiB and declared
about 7 GiB of memory limits. Several workloads have no limits, so these numbers
are sizing evidence, not an upper bound. After recovery the guest used about
1.2 GiB and had about 30 GiB available. All three nodes returned Ready with no
MemoryPressure; the guest kubelet is active and its systemd failure list is empty.
The QEMU guest agent remains unavailable; verification uses SSH with the existing
`/root/.ssh/kubeovn_lab` key, not the host's default key.

Both ATLAHS Docker run steps now use `--memory 8g --memory-swap 8g --cpus 4`.
The already-running quick-test container received the same limits through
`docker update`. Equal memory and memory-swap values prohibit container swap.
If the experiment exceeds 8 GiB, it should fail within its cgroup rather than
consume unbounded host RAM. The full quick test exceeded its memory cap; the smaller paired case study completed. See the ATLAHS technology lab.

## Capacity and recovery approach

Running VM memory ceilings now total 100 GiB: cp1 12, w1 48, w2 32, and Lustre
3 + 2 + 3. This leaves roughly 25 GiB of physical RAM for the hypervisor,
containers, ZFS and transient work. The live MemAvailable snapshot after recovery
was roughly 12 GiB; it is not guaranteed free capacity.

Run `bin/verify-vm102.sh` on servidor before adding workloads and after a recovery.
It requires VM102 running with 24 GiB, at least 8 GiB host MemAvailable, all three
nodes Ready without MemoryPressure, and an active guest kubelet. Inspect pod readiness
separately: Running phase alone does not prove an application healthy. Captured output
is in `docs/evidence/vm102-recovery.txt`.

Keep new experiments bounded and budget their peaks against configured VM ceilings.
Do not automatically reboot an OOM victim into the same overcommitted budget.
If headroom falls below 8 GiB, pause new experiments and investigate consumption.
This check is manual; it is not a scheduler or continuous admission controller.

To restore the old 48 GiB size, first free at least another 16 GiB plus host reserve,
then arrange a graceful guest shutdown, `qm set 102 --memory 49152`, and start it.
Do not copy the entire saved config over unrelated later changes. Re-run node,
headroom and application checks after any sizing change.

## Separate issue: stale SR-IOV unit

`mlx5-sriov-vfs.service` targets `0000:d8:00.0`, which currently identifies a Tesla T4,
and fails writing eight VFs. The actual ConnectX-5 is `0000:5e:00.0`, assigned to VM102
through vfio-pci. The service was left unchanged: moving its address to the passed-through
NIC would violate device ownership. Decide whether to retire the obsolete unit or
implement SR-IOV inside the NIC-owning guest as a separate change.

These checks establish recovery, not long-term peak-load stability or hardware RDMA.
