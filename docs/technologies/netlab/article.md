# netlab: what this lab teaches

netlab turns a topology and addressing model into device configuration and a provider deployment. Here the provider is containerlab and the devices run SONiC. Fabric A has two peers; Fabric B has redundant spines and leaves.

The second fabric makes failure meaningful: withdrawing one path should preserve reachability through another. The EVPN exercise adds an overlay only for the test and removes it afterward. Both underlays here are netlab fabrics; the separate Hedgehog installation validates its API, not a second forwarding implementation.

## A concrete trace

A leaf loopback ping in Fabric B explicitly selects the source loopback. Omitting it can choose a transit address that is not advertised, making the return path fail even when the intended leaf-to-leaf path works. The fault drills test that path while removing an uplink or spine.

## Follow the implementation

Start with [network/netlab](../../../network/netlab), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
