# Slinky: what this lab teaches

Slinky manages Slurm components and worker NodeSets through Kubernetes resources. Its reconciliation can create a worker pod, but the worker must also register successfully with Slurm.

Compare the NodeSet specification, pod placement and scontrol output. This shows where ownership changes from the Kubernetes operator to the batch scheduler. The paired Slurm lab runs one real CPU job and explains the current invalid second worker.

## A concrete trace

Follow the cpu-workers NodeSet to its worker pods and then to Slurm’s node list. Those three views explain why operator reconciliation can succeed while a batch allocation still cannot use a worker. The lab leaves the shared operator configuration intact.

## Follow the implementation

Start with [platform/k8s/slurm/nodeset-cpu.yaml](../../../platform/k8s/slurm/nodeset-cpu.yaml), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
