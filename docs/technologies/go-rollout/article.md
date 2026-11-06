# Go rollout orchestration: what this lab teaches

A safe network rollout is a state machine with externally visible effects. The engine validates a change, snapshots devices, takes writer leases, applies a canary, checks the peer and proceeds only after those checks succeed. A failure triggers restoration and verification.

Use the temporary prefix to trace the whole path. Then break the canary on purpose and watch the rollback. Idempotency, bounded retries and quarantine address different problems: avoiding duplicate effects, handling temporary failure and stopping repeated harmful attempts. Signed deployment events exist, but this lab does not expose a GitHub webhook receiver.

## A concrete trace

The small exercise advertises 10.10.0.0/24 from s1 and checks s2’s table. Withdrawal is a separate explicit change, followed by a no-route check. This distinction matters because a healthy BGP session does not prove that the intended prefix was removed.

## Follow the implementation

Start with [internal/workflow](../../../internal/workflow), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
