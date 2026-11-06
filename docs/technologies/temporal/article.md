# Temporal: what this lab teaches

Temporal persists workflow history so orchestration can survive worker failure. Activities perform device I/O; workflow state determines what comes next. Reusing a workflow identity should return the recorded outcome rather than apply the network change again.

This lab runs the development server with SQLite on the host. That is a durable local exercise, not a highly available Temporal deployment. Inspect the history as well as the peer’s route: one shows orchestration decisions, the other shows their effect.

## A concrete trace

Submit a fresh change identity, then submit the same file again. The second submission should refer to the existing workflow outcome. Restore the prefix through an explicit withdrawal change: cleanup changes the network, while the earlier workflow history remains a record of what happened.

## Follow the implementation

Start with [internal/temporalwf](../../../internal/temporalwf), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
