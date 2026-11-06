# Agent platform construction

The cumulative specification and implementation checklist are in `openspec/changes/add-agent-control-plane/`.

This is an implementation in progress. Do not infer deployed capability from a design document or configuration file. Completion requires the live evidence checklist. Hermes/DeepSeek authors changes; native Codex reviews PRs. Herdr Core runs remote terminals; the Control API supplies durable workflow and status.

## Current deployed foundation

The authenticated API runs as vdc-agents.service on r640, with Temporal execution history and NATS notifications. The console SSH MCP connection is verified from a fresh Codex Go-team session. Four dashboards are provisioned in infrastructure Grafana; their API datasource returned live health observations and the Prometheus scrape is up. Eight Hermes role profiles and the native Codex supervisor are registered. Registration is not execution.

Direct Nous model access has passed an isolated, metered DeepSeek preflight. Runtime dispatch remains disabled while the complete PR and independent native Codex review path is validated. The privileged executor accepts only fixed Herdr operations and reconstructs launches from approved task state. Worker image and tooling versions are pinned in platform/agents/versions.json. Implementation and live acceptance still outstanding are recorded in OpenSpec, including the real GitHub PR/review loop and observable delegation.


## Publication and independent review implementation

The root broker publishes candidate bytes through GitHub's object API without executing the worker checkout's Git configuration, hooks or filters. Publisher and reviewer use verified, separate existing identities. Codex receives scoped read/check tools for an immutable PR head. Checks execute in a separate non-root container without GitHub or Codex credentials. Head changes invalidate approvals; infrastructure and platform policy changes cannot auto-merge. A correction retains the original approval and allowance, with a distinct workflow/container for each attempt and a maximum of three implementation rounds.

This code has passed unit, race and installer upgrade tests. Live PR/review acceptance is still outstanding; GitHub automation and automatic merging remain disabled until configured and validated. Worker and check containers use a dedicated bridge with public HTTP(S) egress and private lab/host traffic blocked. Existing lab network rules are preserved.
