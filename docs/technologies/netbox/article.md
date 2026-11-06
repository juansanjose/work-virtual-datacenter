# NetBox: what this lab teaches

A source of truth becomes useful when changing its data changes the configuration we render. NetBox stores devices, interfaces and routing inputs; our reader normalizes them to the same inventory shape used by the Go engine.

The exercise compares database data, derived inventory and rendered bytes. Its positive control edits a description, observes the resulting artifact change and restores the original. The routing-policy drill goes further and proves a peer learns and then withdraws a route. An old JSON snapshot is not evidence that today’s API read succeeded.

## A concrete trace

The fabric-a fixture and derived inventory must compare as data. The snapshot hash then identifies the exact input used by the renderer. Changing an interface description is a low-impact positive control; changing an advertised prefix tests the full network effect.

## Follow the implementation

Start with [platform/netbox](../../../platform/netbox), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
