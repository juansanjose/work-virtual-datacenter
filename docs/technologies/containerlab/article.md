# containerlab: what this lab teaches

containerlab creates containers and the links described by a topology. It owns the wiring, while FRR or SONiC owns routing inside each container. Those are separate failure domains.

Read the endpoints of a topology link and find both interfaces at runtime. A healthy Docker container does not establish that the expected link or routing daemon exists. Use the FRR lab to trace that distinction without adding another topology.

## A concrete trace

In the reference topology, each link names two container interfaces. Locate that pair in the YAML, then follow it into the FRR configuration. Destroying the topology removes those containers and links, so use the shared reference pair for inspection and a separate sandbox for lifecycle practice.

## Follow the implementation

Start with [network/lab](../../../network/lab), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
