# Agent platform construction

The cumulative specification and implementation checklist are in `openspec/changes/add-agent-control-plane/`.

This is an implementation in progress. Do not infer deployed capability from a design document or configuration file. Completion requires the live evidence checklist. Hermes/DeepSeek authors changes; native Codex reviews PRs. Herdr Core runs remote terminals; the Control API supplies durable workflow and status.

## Current deployed foundation

The authenticated API runs as vdc-agents.service on r640, with Temporal execution history and NATS notifications. The console SSH MCP connection is verified from a fresh Codex Go-team session. Four dashboards are provisioned in infrastructure Grafana; their API datasource returned live health observations and the Prometheus scrape is up. Eight Hermes role profiles and the native Codex supervisor are registered. Registration is not execution.

Direct Nous model access has passed an isolated, metered DeepSeek preflight. Runtime dispatch remains disabled while the complete PR and independent native Codex review path is validated. The privileged executor accepts only fixed Herdr operations and reconstructs launches from approved task state. Worker image and tooling versions are pinned in platform/agents/versions.json. Implementation and live acceptance still outstanding are recorded in OpenSpec, including the real GitHub PR/review loop and observable delegation.


## Publication and independent review implementation

The root broker publishes candidate bytes through GitHub's object API without executing the worker checkout's Git configuration, hooks or filters. Publisher and reviewer use verified, separate existing identities. Codex receives scoped read/check tools for an immutable PR head. Checks execute in a separate non-root container without GitHub or Codex credentials. Head changes invalidate approvals; infrastructure and platform policy changes cannot auto-merge. A correction retains the original approval and allowance, with a distinct workflow/container for each attempt and a maximum of three implementation rounds.

This code has passed unit, race and installer upgrade tests. Live PR/review acceptance is still outstanding; GitHub automation and automatic merging remain disabled until configured and validated. Worker and check containers use a dedicated bridge with public HTTP(S) egress and private lab/host traffic blocked. Existing lab network rules are preserved.

## Live validation findings

GitHub's pinned workflow passed on the implementation branch. Nine remote Herdr spaces show the eight teams and the native Codex supervisor, with fleet status reported through Core's native status protocol. The isolated network reaches Nous and GitHub while refusing private lab and host traffic. The default Docker bridge also cannot reach the official Go proxy here; a fresh host-side `go mod download` populated `/srv/vdc/agents/go-module-cache` from this repository's checksummed dependencies. Worker/check containers mount that cache read-only with `GOPROXY=off` and `GOTOOLCHAIN=local`. Approved dependency changes require refreshing this trusted cache.

The first full task exposed two integration defects: Core's detailed terminal response has an object-valued status; the previous parser expected text. Recovery now attaches to the exact positively observed terminal, using a separate reconciliation workflow without launching a duplicate. The other defect was a host Hermes gateway lock crossing into a container's PID namespace. Container profiles now start from only the role's auth, configuration and role instructions, excluding host daemon state. The failed run remains recorded; it is not reported as a completed implementation.


The local observable role launcher has now passed a fresh native Codex session through Herdr: thread `01a1b227-4a27-7cf2-8b70-85c497ce686a` queried the fleet and Go backlog through MCP, then reported 61,216 account tokens separately from metered usage. Root-owned executor artifacts are protected by a root-owned state parent; only `state/` is service-writable. Browser validation identified Infinity's required `url_options` configuration, which is now supplied explicitly in all agent tables.


A real Hermes/DeepSeek implementation published PR #3 (`36136907549e6a500ef6f3138b85ce3a7296df27`) and passed GitHub's Go checks. Its metered estimate is $0.021571788, derived from 95,478 uncached input, 503,296 cached input and 9,567 output tokens. The Hermes ledger stores uncached input; its JSON result already reports total prompt input. These two source formats map to the same cumulative usage identity.

Live supervisor validation exposed missing packaging and approval configuration: Codex needs its adjacent code-mode host, a static scoped MCP client in the container, and explicit preauthorization of the three bounded review tools. The first tooling-only request for changes was dismissed through an operator recovery path that refuses to clear actual findings or executed checks. Review decisions now require recorded independent check evidence; unavailable tools cannot trigger an implementation correction. Dispatch is paused during this repair. Do not treat a blocked model answer as completed code review.


The first real Go task passed independent native Codex review on its exact head and was integrated through the operator lane into the construction branch as `19cf4f7`. The automated protected-path gate remained closed. Managed research is being added to the existing workflow: explicit task permission, captured read-only source, real Herdr parenting, Qwen/Nous inference, shared accounting and reserved parent/child capacity. Native unmanaged Hermes delegation remains disabled.

The stale-heartbeat acceptance check paused only the existing coordinator observer. The API flagged that real session stale, Prometheus reported one stale agent, and the browser-rendered Grafana fleet panel showed the red stale counter and original heartbeat. Herdr independently confirmed the same Codex terminal still working. Observation was then restored, preserving cumulative account usage.
