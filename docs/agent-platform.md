# Agent platform construction

The cumulative specification and implementation checklist are in `openspec/changes/add-agent-control-plane/`.

This is an implementation in progress. Do not infer deployed capability from a design document or configuration file. Completion requires the live evidence checklist. Hermes/DeepSeek authors changes; native Codex reviews PRs. Herdr Core runs remote terminals; the Control API supplies durable workflow and status.

## Current deployed foundation

The authenticated API runs as vdc-agents.service on r640, with Temporal execution history and NATS notifications. The console SSH MCP connection is verified from a fresh Codex Go-team session. Four dashboards are provisioned in infrastructure Grafana; their API datasource returned live health observations and the Prometheus scrape is up. Eight Hermes role profiles and the native Codex supervisor are registered. Registration is not execution.

Runtime dispatch remains disabled until isolated execution/model preflight is complete. The privileged executor accepts only fixed Herdr operations and reconstructs launches from approved task state. Worker image and tooling versions are pinned in platform/agents/versions.json. Implementation and live acceptance still outstanding are recorded in OpenSpec, including the real GitHub PR/review loop and observable delegation.
