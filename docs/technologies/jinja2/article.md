# Jinja2 configuration rendering: what this lab teaches

Rendering turns validated inventory into reviewable configuration bytes. Jinja2 handles textual layout; the Python renderer validates the address plan and writes a manifest tying inputs to output hashes.

Determinism matters because a reviewer needs to distinguish a semantic change from formatting noise. A scratch render lets us inspect that relationship without changing intended state. The rollout engine then checks provenance so approved bytes cannot silently become different commands.

## A concrete trace

Render into a new temporary directory and open s1.conf beside manifest.json. The manifest ties the inventory revision to device hashes. Edit nothing in the committed baseline during this inspection: the purpose is to understand which bytes would be reviewed before deployment.

## Follow the implementation

Start with [network/ansible](../../../network/ansible), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
