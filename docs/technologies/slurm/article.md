# Slurm: what this lab teaches

Slurm schedules jobs onto registered compute workers. Kubernetes schedules the pods that host those workers. A Running pod can still be invalid in Slurm, which is why both views are required.

The hostname job proves allocation, launch and result collection on a CPU worker. It is deliberately small enough to separate scheduling from application debugging. The second worker currently has a memory-registration mismatch after a VM resize; do not interpret the one-worker result as MPI or GPU scheduling coverage.

## A concrete trace

cpu-workers-0 can run the hostname job. cpu-workers-1 has reported less memory than its registration expects after VM102 was resized. Compare scontrol’s reason and memory fields with the Kubernetes placement before interpreting an idle queue as available capacity.

## Follow the implementation

Start with [platform/k8s/slurm](../../../platform/k8s/slurm), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
