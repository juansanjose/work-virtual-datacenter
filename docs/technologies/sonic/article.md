# SONiC: what this lab teaches

SONiC combines a Linux switch environment, configuration databases and routing services. Its virtual image lets us exercise configuration and BGP without claiming physical ASIC behavior.

This image has a useful debugging lesson: a supervisor status can disagree with the actual bgpd process. Inspect process, interface and protocol state together. Fabric A provides the two-switch exercise; the standalone sandbox is for examining one node.

## A concrete trace

Fabric A uses s1 and s2. The loopback addresses are 10.0.0.1 and 10.0.0.2; their transit link is 10.1.0.0/30. Identify which addresses belong to management, transit and loopback interfaces before interpreting a ping.

## Follow the implementation

Start with [network/lab/sonic-node.clab.yml](../../../network/lab/sonic-node.clab.yml), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
