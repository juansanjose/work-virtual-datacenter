# Lustre CSI: what this lab teaches

CSI connects Kubernetes volume requests to a storage implementation. The HPE driver evaluation uses static Lustre PV/PVC access and a separate, pinned k3s cluster on client 132.

The separate cluster matters because the adopted cluster is outside the driver’s recorded compatibility matrix. Inspect the mounted data, not just Bound status. Teardown disables the evaluation cluster and leaves the shared Lustre filesystem intact.

## A concrete trace

The pod in the evaluation cluster mounts the same filesystem read by client 131. Matching content across those two paths proves more than a Bound PVC. Removing and recreating the test pod also exercises mount lifecycle before shutting down the evaluation cluster.

## Follow the implementation

Start with [platform/k8s/lustre-csi](../../../platform/k8s/lustre-csi), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
