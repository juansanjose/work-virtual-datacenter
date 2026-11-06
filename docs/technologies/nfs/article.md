# NFS persistent storage: what this lab teaches

A PersistentVolumeClaim requests storage independently of a particular pod. The NFS provisioner creates a directory on the host export, and the node mounts it for the workload. Pod replacement should preserve bytes in that directory.

The test writes a marker, replaces the pod and reads it back. That proves this persistence path, not storage high availability or enforced capacity quotas. Diagnose a failed mount at the node and export layers before blaming the application.

## A concrete trace

The provisioner’s StorageClass points to directories under the host’s /srv/k8s export. A PVC can be Bound before a pod successfully mounts it. The persistence test bridges that gap by reading the same bytes after pod replacement.

## Follow the implementation

Start with [platform/k8s/storage](../../../platform/k8s/storage), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
