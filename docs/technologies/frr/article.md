# FRR: what this lab teaches

FRR separates routing protocols from forwarding. BGP learns a peer’s prefixes; a route in the received RIB is stronger evidence than an Established session alone. The two reference routers give us a small known topology before debugging SONiC.

Follow one prefix from its local origin to the other router’s BGP table, then test the link with ping. A successful ping also needs a return route. When a session is up but forwarding fails, compare those layers separately.

## A concrete trace

On r1, locate the origin of `10.10.1.0/24`. On r2, find that prefix in BGP and identify the next hop. If the route disappears while the session stays Established, investigate advertisement and policy before transport.

## Follow the implementation

Start with [network/lab/frr-reference.clab.yml](../../../network/lab/frr-reference.clab.yml), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
