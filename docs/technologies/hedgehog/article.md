# Hedgehog: what this lab teaches

Hedgehog describes fabric intent through Kubernetes resources and controllers. This installation exercises controller initialization, VPC persistence and admission validation with pinned Helm artifacts.

Rejecting an invalid VLAN is useful API evidence. It does not show packets crossing switches: this profile has no switch agents or forwarding dataplane. Fabric B’s forwarding tests belong to netlab and are documented separately.

## A concrete trace

A valid VPC persists and receives defaults; an invalid VLAN is rejected by admission. These tests exercise Kubernetes API integration and policy enforcement. Without enrolled agents and a switching dataplane, there is no corresponding forwarding test to run.

## Follow the implementation

Start with [profiles/underlay-hedgehog.yaml](../../../profiles/underlay-hedgehog.yaml), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
