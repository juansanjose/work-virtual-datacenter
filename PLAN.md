# Scope and acceptance

This repository is a runnable learning lab. The current scope is the [technology index](docs/technologies/README.md), with [dated execution results](docs/validation-2026-11-06.md). Earlier speculative tracks are preserved only in Git history.

Each retained technology has an article explaining its role and a lab describing prerequisites, observable success, failures and cleanup. Commands operate against the actual implementation. Limited exercises state their boundary: Hedgehog API only, software RDMA, single-GPU inference, virtual Redfish lifecycle, and bounded ATLAHS simulation.

The two integrated use cases are [network change orchestration](docs/demos/exoscale-network-change.md) and [inference capacity reconciliation](docs/demos/together-inference-capacity.md). Completion means demonstrating their implemented contracts, including refusal and recovery paths; it does not imply physical provisioning, fleet-wide packing or multi-GPU training.

Cleanup removes unused profiles, generated caches and duplicate tutorials. Retirement requires independent verified backups, recovered configuration and resolved dependencies before any lab VM is destroyed. The adopted cluster and unrelated applications remain outside the retirement set. See [retirement](docs/retirement.md).
