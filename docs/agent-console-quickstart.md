# Agent console quickstart

This is the daily loop for the local Codex role console, the r640 control plane
and the Hermes/DeepSeek engineers. It assumes the platform is already installed.
The Control API is the durable record; a terminal or chat transcript is only a
view of it. This guide describes the workflow, not acceptance status: live
evidence still outstanding is recorded in OpenSpec.

## 1. Open a role on the laptop

```sh
~/vdc-console/bin/open-role coordinator
~/vdc-console/bin/open-role go
```

`coordinator` opens the cross-team role. A team name (`go`, `networking`,
`monitoring`, and so on) opens that team's role directory and instructions. A
fresh role session recovers its context through the Control API, so replacing
the conversation does not lose the backlog.

The laptop Herdr client connects directly to r640 Core for terminal display.
Remote work continues when the laptop disconnects; reattaching observes the
same terminal and does not dispatch a duplicate job. Herdr owns the terminals.
The Control API owns tasks, agents, messages, PRs, usage and observations.

Read-only laptop checks:

```sh
vdc-agent-control agents status --config <client-config.json>
vdc-agent-control agents view --config <client-config.json> --team go
vdc-agent-control agents request --config <client-config.json> --path /v1/tasks --method GET
```

`agents status` reads `/v1/status`. `agents view` follows the fleet. Use
`agents request` for any other read endpoint. `<client-config.json>` is the
role's authenticated client configuration; the built-in default is
`/etc/vdc-agents/client.json`.

## 2. Propose an exact task from a role session

A task is immutable intent bound to a specification revision. The required
fields are the ones in `internal/agents.Task`:

```json
{
  "id": "short-stable-task-id",
  "team": "go",
  "title": "one-line outcome",
  "prompt": "what to implement, and what not to change",
  "repository": "github.com/juansanjose/work-virtual-datacenter",
  "base_commit": "<full 40-character base SHA>",
  "base_branch": "main",
  "spec_change": "add-agent-control-plane",
  "spec_revision": "<full 40-character approved spec SHA>",
  "spec_tasks": ["3.4", "5.3"],
  "acceptance": ["observable acceptance criterion"],
  "allowed_paths": ["docs/example.md"],
  "dependencies": [],
  "estimate_usd": 0.2
}
```

Use full immutable commit SHAs, the approved spec revision, explicit acceptance
criteria and the narrowest `allowed_paths`. `allow_research: true` is the only
way a task may authorize a registered read-only Qwen child; it is not implied.

From the role session, the MCP `propose_task` tool records the task. The
equivalent verified CLI form is:

```sh
vdc-agent-control agents request --config <client-config.json> \
  --method POST --path /v1/tasks --file task.json
```

This returns the task ID. Proposal does not approve, reserve budget or execute
anything. A coordinator can propose; only an operator can approve.

## 3. Operator approval on r640 (operator-only)

Approval is an r640 operator action, never a laptop or worker action. Read the
task and its **actual** digest from the API first:

```sh
vdc-agent-control agents request --config <operator-client-config> \
  --path /v1/tasks/<task-id> --method GET
```

The returned task row includes `digest`, the SHA-256 of the intent fields
(execution fields such as status, agent, attempt and URLs are excluded). Check
the task ID, team, repository, full base/spec SHAs, spec tasks, allowed paths,
dependencies and price allowance. If any intent field is wrong, propose a new
task; do not approve and edit around it. Any change to intent changes the
digest.

Approve exactly that digest with an operator-scoped client. Run this on r640 as
the operator principal, not from a laptop role session:

```sh
vdc-agent-control agents request --config <operator-client-config> \
  --method POST --path /v1/tasks/<task-id>/approve --file approve.json
```

where `approve.json` contains only:

```json
{"digest": "<digest from GET /v1/tasks/<task-id>>"}
```

A missing, mismatched or superseded digest is refused. Approval is immutable;
it does not authorize deployment.

## 4. Hermes/DeepSeek implementation

After admission, the coordinator reserves the task allowance and launches the
implementation in an isolated worktree and fixed non-root container through
Herdr Core. Implementation uses
`deepseek/deepseek-v4.1-flash-1017`; investigation uses
`qwen/qwen3.8-flash`. Workers have no merge, host-root or Docker credentials.

Track progress with `agents status`, the task read or the Herdr terminal. A PR
is published only for the verified task branch. If a runtime handle is
uncertain after a disconnect or restart, reconcile it before retrying; the
same task, PR and usage identities are reused, not duplicated.

## 5. Independent review, corrections and merge

Native Codex (`gpt-6.1-sol`) reviews the immutable PR head in a separate
workspace with scoped read/check tools. Review is independent of the author and
binds to the exact head SHA. Checks run in a separate non-root container
without GitHub or Codex credentials.

If review requests changes, the task receives bounded corrections. Each attempt
uses a distinct workflow and container; the original approval and allowance are
retained, and at most three implementation rounds are allowed. A new commit
invalidates the prior head approval, so review and checks must run again.

**Automatic merge** applies only to ordinary eligible application, docs, tests
and helper changes. It requires all of:

- changed files inside the approved `allowed_paths`;
- a passing independent native Codex approval on the current exact head;
- required checks passing;
- the approved base still current and the approval not withdrawn.

A moved base, a new head or a withdrawn approval refuses the merge. Automatic
merging is enabled only by operator configuration and is never assumed by a
task; when it is disabled, the PR waits for the operator lane.

**Protected changes never auto-merge.** Infrastructure, dependencies, CI,
credentials, permissions, deployment and control policy require operator
integration. The conservative gate includes paths such as `.github/`,
`.codex/`, `.agents/`, `.hermes/`, `openspec/`, `platform/`, `network/`,
`inventory/`, `internal/agents/`, `cmd/`, `go.mod`, `go.sum`, `Makefile`, and
security-sensitive names.

**Deployment is separate.** A merge never deploys. Deployment needs its own
immutable authorization bound to the task, full commit, SHA-256 artifact
digest, deploy/rollback action, explicit targets and an expiry within 24 hours.
Only an operator approves that exact digest, and any change to commit,
artifact, action or target invalidates it. Authorization records report
`execution_enabled: false`; no generic deployment command endpoint exists, and
an adapter must recheck the exact operation immediately before any mutation.

## 6. Dashboards

Grafana on the existing pmon instance:

- Fleet: http://192.168.1.36:3001/d/vdc-agents-fleet
- Usage: http://192.168.1.36:3001/d/vdc-agents-usage
- Delivery: http://192.168.1.36:3001/d/vdc-agents-delivery
- Health: http://192.168.1.36:3001/d/vdc-agents-health

Dashboard UIDs are `vdc-agents-fleet`, `vdc-agents-usage`,
`vdc-agents-delivery` and `vdc-agents-health`. The dashboards aggregate
Control API and `vdc_agents_*` metrics. The separate legacy `hermes_*` source is
not additive with these counters without session reconciliation.

## 7. Read status correctly

- **The Control API is authoritative.** `/v1/status` is the reconciled
  projection of the SQLite registry, Temporal execution, GitHub PR/review facts
  and timestamped lab observations. Prefer it over chat memory, terminal
  scrollback or a dashboard.
- **Account tokens are not dollars.** Native Codex usage is account-billed
  (`billing: "account"`) and may have `cost_usd: null` with
  `cost_kind: "unavailable"`. It does not consume the metered budget.
- **Metered dollars are estimates.** Hermes/Nous implementation, review and
  research usage is estimated from reported tokens and configured prices, with
  daily caps of $3 implementation, $1.50 review and $0.50 research inside a $5
  ceiling. Reservations are conservative; recorded usage can stop execution.
- **Unknown and stale are explicit.** Observations carry an `observed`
  timestamp and a `stale` flag (older than two minutes or unparseable). Stale
  or missing data is not success and is not proof that a process stopped.
  An unresolved child or runtime keeps its lease reserved until reconciled.
- **Duplicates are suppressed.** Events carry stable idempotency identities;
  redelivery after restart does not create a second job, PR, merge or usage
  row. Reattachment observes existing runtime handles first.

## 8. Operator inspection for unresolved work (r640)

These commands are operator-only because they read executor state or authorize
a bounded retry. They do not launch unbounded inference or deploy.

```sh
# Inspect or attach to an uncertain task runtime.
vdc-agent-control agents reconcile-runtime --config /etc/vdc-agents/executor.json --task <task-id>

# Authorize a bounded reviewer retry for an exact head after prior termination.
vdc-agent-control agents retry-review --config /etc/vdc-agents/executor.json --task <task-id> --head <full SHA>

# Authorize a check retry for an exact head.
vdc-agent-control agents retry-check --config /etc/vdc-agents/executor.json --task <task-id> --head <full SHA>

# Reconcile an unresolved research child; never starts inference.
vdc-agent-control agents reconcile-research --config /etc/vdc-agents/executor.json --child <child-id>
```

To adopt an operator-implemented PR for independent review, prepare a normal
specification-bound task JSON with `review_only: true`, the exact base
commit/branch and explicit changed paths, then run as root on r640:

```sh
vdc-agent-control agents adopt-review --config /etc/vdc-agents/executor.json \
  --file intent.json --number <PR> --head <full SHA>
```

Adoption validates the current GitHub base/head, repository and paths before
recording exact operator approval. Imported candidates never auto-merge.
Read the persisted review thread through
`vdc-agent-control agents request --config <operator-client-config> --path /v1/review_threads/<task-id> --method GET`.

To stop new dispatch or standing checks, the operator can pause the platform:

```sh
vdc-agent-control agents request --config <operator-client-config> \
  --method POST --path /v1/pause
vdc-agent-control agents request --config <operator-client-config> \
  --method POST --path /v1/resume
```

Pause stops new admission and standing checks; it does not by itself cancel a
running task. Inspect the task and runtime before deciding whether to cancel.
Cancellation is an operator action at `/v1/tasks/<task-id>/cancel`.

Do not re-run a task, review or merge blindly. Reconcile the exact external
effect first: an unknown outcome is not a failure that permits a duplicate.
