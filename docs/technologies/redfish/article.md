# Redfish and host lifecycle: what this lab teaches

Redfish provides a hardware-management API vocabulary. This repository implements a limited adapter over KubeVirt: identity, inventory, power and disk boot selection. Unsupported BIOS, PXE and virtual-media operations explicitly return 501.

The lifecycle state machine adds persisted transitions and health gates. Refusing ready while a guest is off is an essential result. Draining currently records a decision and does not evict workloads; these tests demonstrate a virtual lifecycle contract rather than physical server provisioning.

## A concrete trace

The unauthenticated Systems request should return 401. A supported power action must agree with the VMI’s actual state; an unsupported boot mechanism must return 501. Those negative outcomes are part of the contract, not failures to hide.

## Follow the implementation

Start with [internal/hostlifecycle](../../../internal/hostlifecycle), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
