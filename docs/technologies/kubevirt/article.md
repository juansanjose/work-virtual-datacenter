# KubeVirt: what this lab teaches

KubeVirt represents virtual machines as Kubernetes objects. A VM describes desired configuration; a VMI represents a running instance. A stopped VM without a VMI is therefore a normal state.

The disposable bm-01 guest lets us test lifecycle operations without changing the Proxmox cluster VMs. Manual run strategy gives the Redfish adapter control over power transitions. Observe the VMI as independent evidence of a power operation’s effect.

## A concrete trace

bm-01 is a Kubernetes VM resource, not Proxmox VM100. When it is powered on, a VMI and virt-launcher pod appear. Powering it off should remove the running instance while preserving the VM definition for another test.

## Follow the implementation

Start with [platform/k8s/virtual-baremetal](../../../platform/k8s/virtual-baremetal), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
