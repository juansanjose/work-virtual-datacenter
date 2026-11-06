# Agent platform construction

The cumulative specification and implementation checklist are in `openspec/changes/add-agent-control-plane/`.

This is an implementation in progress. Do not infer deployed capability from a design document or configuration file. Completion requires the live evidence checklist. Hermes/DeepSeek authors changes; native Codex reviews PRs. Herdr Core runs remote terminals; the Control API supplies durable workflow and status.

## Current deployed foundation

The authenticated API runs as vdc-agents.service on r640, with Temporal execution history and NATS notifications. The console SSH MCP connection is verified from a fresh Codex Go-team session. Four dashboards are provisioned in infrastructure Grafana; their API datasource returned live health observations and the Prometheus scrape is up. Eight Hermes role profiles and the native Codex supervisor are registered. Registration is not execution.

Direct Nous model access has passed an isolated, metered DeepSeek preflight. Dispatch is enabled for exact approved tasks; automatic merging remains disabled during acceptance. The privileged executor accepts only fixed Herdr operations and reconstructs launches from approved task state. Worker image and tooling versions are pinned in platform/agents/versions.json. Implementation and live acceptance still outstanding are recorded in OpenSpec, including the real GitHub PR/review loop and observable delegation.


## Publication and independent review implementation

The root broker publishes candidate bytes through GitHub's object API without executing the worker checkout's Git configuration, hooks or filters. Publisher and reviewer use verified, separate existing identities. Codex receives scoped read/check tools for an immutable PR head. Checks execute in a separate non-root container without GitHub or Codex credentials. Head changes invalidate approvals; infrastructure and platform policy changes cannot auto-merge. A correction retains the original approval and allowance, with a distinct workflow/container for each attempt and a maximum of three implementation rounds.

This code has passed unit, race and installer upgrade tests. Real PR publication and independent review have passed on PR #3. GitHub publication/review is enabled; automatic merging remains disabled during acceptance. Worker and check containers use a dedicated bridge with public HTTP(S) egress and private lab/host traffic blocked. Existing lab network rules are preserved.

## Live validation findings

GitHub's pinned workflow passed on the implementation branch. Nine remote Herdr spaces show the eight teams and the native Codex supervisor, with fleet status reported through Core's native status protocol. The isolated network reaches Nous and GitHub while refusing private lab and host traffic. The default Docker bridge also cannot reach the official Go proxy here; a fresh host-side `go mod download` populated `/srv/vdc/agents/go-module-cache` from this repository's checksummed dependencies. Worker/check containers mount that cache read-only with `GOPROXY=off` and `GOTOOLCHAIN=local`. Approved dependency changes require refreshing this trusted cache.

The first full task exposed two integration defects: Core's detailed terminal response has an object-valued status; the previous parser expected text. Recovery now attaches to the exact positively observed terminal, using a separate reconciliation workflow without launching a duplicate. The other defect was a host Hermes gateway lock crossing into a container's PID namespace. Container profiles now start from only the role's auth, configuration and role instructions, excluding host daemon state. The failed run remains recorded; it is not reported as a completed implementation.


The local observable role launcher has now passed a fresh native Codex session through Herdr: thread `01a1b227-4a27-7cf2-8b70-85c497ce686a` queried the fleet and Go backlog through MCP, then reported 61,216 account tokens separately from metered usage. Root-owned executor artifacts are protected by a root-owned state parent; only `state/` is service-writable. Browser validation identified Infinity's required `url_options` configuration, which is now supplied explicitly in all agent tables.


A real Hermes/DeepSeek implementation published PR #3 (`36136907549e6a500ef6f3138b85ce3a7296df27`) and passed GitHub's Go checks. Its metered estimate is $0.021571788, derived from 95,478 uncached input, 503,296 cached input and 9,567 output tokens. The Hermes ledger stores uncached input; its JSON result already reports total prompt input. These two source formats map to the same cumulative usage identity.

Live supervisor validation exposed missing packaging and approval configuration: Codex needs its adjacent code-mode host, a static scoped MCP client in the container, and explicit preauthorization of the three bounded review tools. The first tooling-only request for changes was dismissed through an operator recovery path that refuses to clear actual findings or executed checks. Review decisions now require recorded independent check evidence; unavailable tools cannot trigger an implementation correction. Dispatch was paused during this repair and resumed after the independent test and final review passed. A blocked model answer is not completed code review.


The first real Go task passed independent native Codex review on its exact head and was integrated through the operator lane into the construction branch as `19cf4f7`. The automated protected-path gate remained closed. Managed research is being added to the existing workflow: explicit task permission, captured read-only source, real Herdr parenting, Qwen/Nous inference, shared accounting and reserved parent/child capacity. Native unmanaged Hermes delegation remains disabled.

The stale-heartbeat acceptance check paused only the existing coordinator observer. The API flagged that real session stale, Prometheus reported one stale agent, and the browser-rendered Grafana fleet panel showed the red stale counter and original heartbeat. Herdr independently confirmed the same Codex terminal still working. Observation was then restored, preserving cumulative account usage.


## Standing checks and deployment authority

`POST /v1/schedules` proposes an immutable health (15-minute) or domain (daily) check for a team. Only an operator can approve its exact digest through `/v1/schedules/<id>/approve`. Checks inspect current persisted observations and workflow facts, write replay-safe `/v1/schedule_runs` records, and put findings/daily reports into the team inbox. They do not start model calls, approve implementation, or deploy. Unknown or stale telemetry remains explicit; Kubernetes, Slurm, networking and bare-metal domain telemetry still need their specific adapters. The scheduler does not invent a healthy domain from host metrics. Pausing the platform stops standing checks too.

`POST /v1/deployments` proposes a separate immutable operation with task, full commit, SHA-256 artifact digest, deploy/rollback action, explicit target identifiers and expiry within 24 hours. Only an operator can approve its exact digest through `/v1/deployments/<id>/approve`. Any commit, artifact, action or target change invalidates authorization. Records are queryable from the same Control API. This is the authorization boundary; no generic deployment command endpoint exists, and records report `execution_enabled: false`. A future fixed deployment adapter must resolve and recheck the actual operation against `AuthorizesDeployment` immediately before mutation.

Managed model sessions use isolated runtime profiles under `/srv/vdc/agents`; the existing token exporter reads only `/root/.hermes/state.db`. The recorded read-only reconciliation found no session overlap. Agent dashboards use only Control API and `vdc_agents_*`; existing `hermes_*` dashboards describe the separate legacy source. Do not add these counters together without session reconciliation. See `docs/evidence/agent-platform/exporter-reconciliation.json`.


The enforced metered categories are implementation $3/day, review $1.50/day and research $0.50/day, all within the $5/day ceiling. Native Codex account tokens do not consume metered categories. Task admission reserves its full allowance conservatively against implementation. A managed Qwen child reserves $0.10 of research capacity inside that same task allowance; this category lease does not add a second global task reservation. Recorded usage can stop the execution when a task, category or daily limit is reached. Provider billing remains estimated from reported tokens and configured prices.

Standing policies are enabled for all eight teams and the supervisor: 18 approved read-only checks. Initial daily reports correctly identified four teams without domain telemetry. Deployment authorization passed live refusal checks for coordinator approval, changed targets, stale digests and forged approval fields; no deployment execution was enabled. The full construction PR is #6, monitoring PR #1 and the managed parent/child task PR #5. GitGuardian's PR #6 finding points to the POSIX `getpwnam` test mock in the foundational commit; the fixture now uses the clearer `user_accounts` alias. The historical finding remains visible for classification in GitGuardian.


## Existing construction PR review

For a PR already implemented by an operator, prepare a normal specification-bound task JSON with `review_only: true`, the exact base commit/branch and explicit changed paths. As root on r640 run `vdc-agent-control agents adopt-review --config /etc/vdc-agents/executor.json --file <intent.json> --number <PR> --head <full SHA>`. Adoption validates the current GitHub base/head, repository and paths before recording exact operator approval. It starts independent native review without launching Hermes or reserving implementation spend. Findings go to GitHub and block the candidate for operator correction. Imported candidates never auto-merge. Re-adoption after a correction preserves the task intent and native PR thread. Read the persisted thread through `/v1/review_threads/<task-id>`.

The real managed parent/child task completed, passed independent exact-head Codex review and was integrated into the construction branch as `6cb86dd7e7435ac482939536f0ae16283abc7f2d` (PR #5). The evidence in `docs/evidence/agent-platform/parent-child-pr.json` binds actual model/session/terminal identities, the real Core parent, child isolation, unique usage reports, one PR, independent review, merge SHA and unchanged worker identity across two service restarts.


## Independent construction findings and corrections

Native Codex reviewed construction head `6cb86dd` in thread `01a1b2af-0101-78b0-888e-61fadc42488a`, passed isolated Go tests, and formally requested four corrections on PR #6. The saved review is `docs/evidence/agent-platform/construction-review-r1.json`. Corrections retain unresolved child capacity and research reservations until exact container termination and usage are verified, preserve the original accounting day across midnight and replay, preserve executable bits in immutable snapshots, and aggregate all monitoring targets with failure priority and oldest freshness. Each has a focused regression test. Operator reconciliation of an unresolved child is `vdc-agent-control agents reconcile-research --config /etc/vdc-agents/executor.json --child <id>`; it never launches inference and refuses missing or ambiguous container evidence.

Long fixed checks no longer block independent file reads in the scoped MCP bridge: at most four calls run concurrently, with synchronized JSON-RPC replies and a concurrency test. Native review results bind actual session and turn identities, so a new review turn can replace a dismissed tooling result while publication retries remain idempotent. Expanded operator-approved review scopes retain the existing PR thread and reject a second simultaneous candidate for that PR. Ordinary automatic merges recheck the approved base and current exact-head native reviewer approval; a moved base or withdrawn approval refuses merging. Waiting admission reasons remain visible without changing immutable task approval.

The live budget and missing-dependency refusal cases each remained approved with zero attempts, no runtime agent, no workflow ID and no container throughout observation, then only those two fixtures were cancelled and their tracking issues closed. See `docs/evidence/agent-platform/admission-refusals.json`. No inference or lab mutation occurred in these negative cases.


The resumed second construction review confirmed all four corrections and requested two more changes: rearm an authorized tooling retry after verified prior termination, and reserve the shared check capacity across concurrent MCP calls. The persisted second review uses the same native PR session, with one cumulative account-usage row across turns (`construction-review-r2.json`). Check admission now holds a durable single slot, including unresolved checks; file reads remain concurrent. Reviewer retries use distinct bounded runtime/terminal handles, preserve the PR thread and evidence, require stopped-runtime proof and a valid tooling authorization, and stop after three runtime attempts. The initial credential-free check runs before native inference, so cold compilation consumes no Codex waiting turns. GitHub task errors are isolated so unrelated reconciliation continues. Cancellation and pause are rechecked before external effects; active review scopes are watched for cancellation.

Runtime readiness is refreshed by `vdc-agent-runtime-validation.timer` every six hours, with five-minute retry on failure. The fixed read-only provider catalog request verifies both configured Nous models and finite token prices and confirms the exact locally installed image. It does not start inference or change image/model pins. It refreshes only dedicated Nous authentication snapshots, preserves the original inference-preflight timestamp, and honors disabled operator gates. Validation errors block new implementation dispatch until the metadata check recovers; the current readiness is exposed as the `runtime-validation` observation. This avoids requiring a manual daily readiness refresh.
