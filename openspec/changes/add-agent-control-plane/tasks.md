## 1. Specification and console
- [x] 1.1 Install/checksum-pin OpenSpec and validate these artifacts.
- [x] 1.2 Create local role repository, instructions, launchers and MCP configuration.
- [x] 1.3 Record linked monitoring change and cumulative decisions.

## 2. Durable control plane
- [x] 2.1 Implement SQLite registry, tasks, events, messages, usage and replay-safe projections.
- [x] 2.2 Implement authenticated Control API, CLI and MCP client with operator separation.
- [ ] 2.3 Implement budget/resource gates, dependencies, cancellation and Temporal execution.
- [ ] 2.4 Implement restart reconciliation, NATS notifications and schedules.

## 3. Runtime and GitHub
- [x] 3.1 Register eight workers and supervisor; validate direct Nous model access and prices.
- [x] 3.2 Implement isolated worktrees and non-root container runner through Herdr Core.
- [ ] 3.3 Implement structured Hermes/Codex event adapters, exact session recovery and observable delegation.
- [ ] 3.4 Implement PR publication, independent Codex review, discussion/fix loop and merge policy.
- [x] 3.5 Implement exact deployment approval boundary without modifying shared lab during implementation.

## 4. Visibility
- [ ] 4.1 Integrate every agent/child with Herdr terminal or transcript views.
- [x] 4.2 Provision fleet, spending, PR and health dashboards in existing pmon Grafana.
- [x] 4.3 Reconcile existing usage exporter without duplicate totals; add alerts.

## 5. Acceptance (live evidence required)
- [x] 5.1 Fresh local Codex role recovers context through MCP.
- [ ] 5.2 Real Hermes Go task plus registered child creates PR; native Codex finds/reviews/fixes through GitHub.
- [ ] 5.3 Disconnect/restart/duplicate events do not duplicate jobs, PRs, merges or usage.
- [ ] 5.4 API, Herdr and Grafana agree within freshness bounds; failed checks and stale agents visible.
- [ ] 5.5 Protected changes, stale approvals, exhausted budgets and missing dependencies refuse execution.
- [ ] 5.6 Enable all teams and approved schedules; synchronize/archive only after acceptance.
