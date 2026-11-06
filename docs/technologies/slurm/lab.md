# Slurm: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

## Inspect both schedulers

```bash
kubectl -n slurm get pods
kubectl -n slurm get nodesets
kubectl -n slurm exec slurm-controller-0 -c slurmctld -- sinfo
kubectl -n slurm exec slurm-controller-0 -c slurmctld -- scontrol show node cpu-workers-0
kubectl -n slurm exec slurm-controller-0 -c slurmctld -- scontrol show node cpu-workers-1
```

Find the `cpu-workers` partition, worker state, configured memory and reason for any unavailable node.
On the 2026-11-06 tutorial check, worker 0 was idle. Worker 1 was `inval` with Low RealMemory: it reported
24030 MiB after VM102 was resized, while its Slurm registration still expected 48174 MiB. Its pod being
Running did not make it schedulable.

Do not mark it resumed to hide a registration mismatch. Correct/re-register the worker's Slurm memory
configuration to match its actual allocation before expecting two-worker jobs. That repair is separate
from this short job exercise; do not increase Proxmox memory without rechecking the host budget.


## Submit a bounded job

```bash
kubectl -n slurm exec slurm-controller-0 -c slurmctld -- \
  srun --immediate=10 --partition=cpu-workers --time=00:00:30 --nodes=1 --ntasks=1 hostname
```

A pass prints a compute worker hostname, not the controller hostname, and returns zero. This command
completed on `cpu-workers-0` during the tutorial check. It exercises allocation, job launch and return of
a CPU task. It does not prove GPU scheduling or distributed MPI.

Inspect the queue afterward:

```bash
kubectl -n slurm exec slurm-controller-0 -c slurmctld -- squeue
```

The completed hostname job should no longer be running. If a later job is queued, read its reason; zero
idle nodes, invalid registration and requested resources are different problems. To cancel your own stuck
job, get its numeric ID from squeue and run `scancel JOB_ID` through the same exec command. Do not cancel
other users' jobs. A time limit applies to running work; it does not guarantee a queued job starts promptly.

The NodeSet declaration is `platform/k8s/slurm/nodeset-cpu.yaml`. Inspect it before applying changes;
reapplying it is a configuration change, not a status check. Cleanup: a completed hostname job leaves no
application service or PVC to remove.

[Historical CPU job](../../evidence/vdc-slurm-cpu-job.txt) · [Project index](../README.md)
