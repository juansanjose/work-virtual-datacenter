# Design

## Decisions (cumulative)
1. Go is the deterministic coordinator; Temporal is the execution history, SQLite the durable registry/status/usage projection, NATS notifications only.
2. Eight teams: virtualization, compute, kubernetes, slurm, networking, baremetal, monitoring, go. One Hermes worker profile per team, observable registered children only.
3. Local Codex role directories are the main team interface; direct Hermes access remains available. All conversations recover context through the API.
4. Hermes uses Nous directly: qwen/qwen3.8-flash for investigation; deepseek/deepseek-v4.1-flash-1017 for implementation. No custom/auto or semantic router.
5. Supervisor is native Codex CLI gpt-6.1-sol with medium reasoning and the existing r640 account login; one thread per PR and exact head-SHA review binding.
6. Herdr Core on r640 owns remote terminals. Coordinator starts visible jobs there. API is NOT required for Herdr's native terminal display; it supplies workflow/usage/PR facts.
7. Every agent has an ID, parent ID, root task, runtime session, role/model, heartbeat and optional Herdr terminal. Internal children have transcript views, never fabricated terminals.
8. Two implementation slots plus one review slot, 1 vCPU/2 GiB per worker, total 8 GiB platform memory, 8 GiB host headroom, 30-minute/60-turn worker limit, 3 correction rounds.
9. Hermes accounted budget $5/day ($3 implementation, $1.50 review, $0.50 investigation/conversation initially; Codex account usage separate). Reserve before dispatch, account all attempts and children, distinguish unknown/estimated/actual.
10. Workers have no merge, host root or Docker credentials. Privileged runner exposes only fixed container launches. Publication/review identities separate; tests have no privileged credentials.
11. Eligible docs/tests/application/helper changes may auto-merge after review/checks. Infrastructure, dependencies, CI, credentials, permissions, deployment and control policy require operator approval. New commits invalidate readiness.
12. Separate deployment authorization binds commit, artifact digest, action and targets; GitHub comments and agent text cannot impersonate the operator.
13. Existing pmon Grafana (192.168.1.36:3001) and Prometheus are used; aggregate metrics plus API detail tables, no unbounded task IDs in metrics. Monitoring repo owns provisioning.
14. GitHub polling 30 seconds/full reconciliation 5 minutes; scheduled checks 15 minutes and domain inspections daily; only approved standing policies authorize implementation.
15. On restart reconcile exact runtime handles and external effects before retrying. Missing/stale observations are not success or proof of termination.

## Interfaces and storage
Versioned HTTP /v1 endpoints expose status, agents, tasks, messages, PRs, usage, observations and events. Bearer principals have read, worker or operator scope. A local operator credential is never exposed through MCP or worker tools. MCP stdio over SSH is a client of these services. SQLite transactions append deduplicated events and update projections together; workflow/activity updates are idempotent. Temporal workflows coordinate attempts, dependencies, review/fix cycles and cancellation. NATS delivery failure cannot lose authoritative state.

## Execution
Each task pins an approved spec revision and repository/base commit. Prepare a detached isolated worktree, register the attempt, reserve resources, then launch the fixed container through Herdr Core. Runtime event adapters persist exact session IDs, progress and usage. Unknown process outcomes block duplicate execution until reconciled. Publish only verified task branches. A separate Codex review workspace uses trusted instructions outside PR-controlled files. GitHub effects have stable task/PR identities and are reconciled before retries.

## Rollout
Deliver one real Go-team task and child first, then dashboards and all teams. Validate live model access and prices before enabling unattended work. Keep unimplemented gates closed rather than making safety claims based on configuration alone.
