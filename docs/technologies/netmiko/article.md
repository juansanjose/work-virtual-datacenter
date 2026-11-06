# Netmiko: what this lab teaches

Netmiko is the Python SSH transport used by the device adapter. It manages an interactive network CLI session; the adapter still owns parsing, intended-state comparison and deciding which configuration operations are safe.

The exercise compares the Python and Go views of the same SONiC devices and makes a bounded configuration change. Agreement across transports is useful evidence that the shared state contract is meaningful. A successful SSH login alone would prove much less.

## A concrete trace

The adapter lives in network/ansible/device_ops.py. Trace how it opens a session, reads a configuration, decides what differs and verifies the result. Transport success and configuration success are different signals; command rejection must survive every wrapper.

## Follow the implementation

Start with [network/ansible/device_ops.py](../../../network/ansible/device_ops.py), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
