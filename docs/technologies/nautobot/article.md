# Nautobot: what this lab teaches

Nautobot is a second inventory implementation in this lab. Its data model differs from NetBox, so the reader translates both into one explicit contract before comparison.

Agreement means the normalized facts match, not that the applications have identical schemas or that two controllers should compete to configure switches. The disagreement drill shows which field diverged and restores it. This is a way to test an integration boundary before using it as a deployment input.

## A concrete trace

NetBox and Nautobot store some facts in different models. Compare the normalized interface description for s1 Ethernet0, deliberately change it in one system, and inspect the field-level difference. Restore the fixture before rendering from either system.

## Follow the implementation

Start with [platform/nautobot](../../../platform/nautobot), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
