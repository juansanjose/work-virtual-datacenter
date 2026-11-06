# Agent-operated virtual datacenter

## Why
The lab needs persistent domain engineers which can implement an approved backlog, collaborate through GitHub, and remain observable after the operator disconnects. Local Codex conversations must be replaceable entry points, not the only copy of project state.

## What Changes
- Add a Go agent control plane with durable task execution, messages, approvals, status and usage accounting.
- Add eight Hermes engineering profiles; native Codex independently reviews their PRs.
- Add reusable local Codex role directories and an MCP bridge over SSH.
- Run visible remote jobs through Herdr Core; register every subagent.
- Extend existing infrastructure Grafana with fleet, spending, delivery and health dashboards.

## Capabilities
### New Capabilities
- `agent-registry`: identities, parent/child relationships, sessions and heartbeats.
- `task-dispatch`: approved specification-bound backlog and durable execution.
- `team-messaging`: durable team/task conversations and handoffs.
- `supervisor-review`: independent Codex review and GitHub correction cycles.
- `agent-approvals`: operator authorization and protected merge/deployment boundaries.
- `agent-status`: single authenticated query surface and reconciliation.
- `agent-usage`: deduplicated token/cost accounting and budget reservations.
- `session-visibility`: local role entry points and native remote Herdr terminals.
- `agent-monitoring`: existing Grafana integration and lab health summaries.

## Impact
Implementation extends cmd/vdc and internal/agents without changing existing lab commands. Linked console and monitoring changes live in their owning repositories. Runtime state lives under /srv/vdc/agents. No implicit deployment follows an agent PR merge.
