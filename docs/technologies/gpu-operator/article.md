# NVIDIA GPU Operator: what this lab teaches

GPU Operator manages the Kubernetes components needed to expose NVIDIA GPUs to workloads. This cluster’s existing release is adopted. A healthy operator pod alone does not prove a workload can allocate a GPU or run inference.

Trace allocatable GPU resources on k8s-w1 to the vLLM acceptance test. That pairs operator state with a real consumer. The project does not claim DRA allocation or multi-GPU training from this device-plugin inference path.

## A concrete trace

k8s-w1 advertises nvidia.com/gpu=1. The inference acceptance suite consumes that resource and generates text, then releases it. GPU Operator’s completed CUDA validator is another observation, but neither result establishes resource sharing or DRA allocation.

## Follow the implementation

Start with [versions.yaml](../../../versions.yaml), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
