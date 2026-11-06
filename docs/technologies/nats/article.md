# NATS JetStream: what this lab teaches

JetStream stores events and tracks a durable consumer’s progress. An event can be delivered again when acknowledgment is lost, so consumers need stable identities and idempotent handling rather than an assumption of exactly one delivery.

The reaction worker hands drift observations to bounded remediation workflows. Its acknowledgment boundary matters: acknowledging before handing off work can lose the repair; acknowledging too late can repeat it. Use a separate tutorial consumer to inspect delivery without advancing the remediation consumer.

## A concrete trace

A durable consumer remembers acknowledgments, not the screen output from your last terminal. The same tutorial consumer should receive pending events once and then report none on a second run. Removing that consumer discards its delivery position while leaving the stream intact.

## Follow the implementation

Start with [internal/events](../../../internal/events), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
