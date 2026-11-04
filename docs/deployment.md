# The merge-triggered deployment entry point

`vdc deploy` is where a merged change becomes a deployment. It takes a webhook event, authenticates
it, decides against a documented policy whether it may deploy at all, pins the artifacts to the commit
the event names, checks the fabric against its baseline, and then deploys under an identity derived
from the repository, the commit and the artifact revision.

```bash
make verify-deploy                       # 16 checks: every refusal path, a deployment, a replay
./bin/vdc deploy --event EV.json --signature-file EV.sig --secret-file /srv/vdc/webhook-secret --dry-run
```

## Order is the design

1. **Authenticate.** An unsigned or badly signed event is a credential failure (exit 1), not a policy
   refusal, and it never reaches the decision. The signature is an HMAC-SHA256 over the *raw body
   bytes*: re-serialising a JSON payload can change whitespace and key order, and a signature over a
   reserialised body proves nothing about what was sent.
2. **Decide.** The policy below, producing a reason rather than a bare failure.
3. **Pin the artifacts.** The bytes on disk must be the bytes in the commit the event names, checked
   in both directions (below).
4. **Check the baseline.** The fabric must be where the deployment thinks it is starting from. A
   fabric that has already drifted is not a fabric to change, because then nothing can be attributed
   to the change (exit 2, and `--allow-drift` records that you meant it).
5. **Deploy** under the deployment identity, which is also the workflow ID.

## The policy

| Event | Decision |
|---|---|
| a merged pull request into `main` | deploy |
| a push to `main` | deploy |
| an unmerged pull request | refuse: "not merged; deployments come from merges" |
| a merge into another branch | refuse: names the branch it targeted |
| a push to a topic branch | refuse: names the branch it pushed to |
| a commit that is not the one the artifacts came from | refuse: "superseded", naming both commits |
| no repository, or no commit | refuse: the event does not say what to deploy |
| a checkout with no commit to compare against | refuse: nothing to compare, so nothing to trust |

Every refusal text is asserted in `bin/verify-deploy.sh`, so the messages cannot drift away from the
behaviour they describe.

## Identity and replay

`deploy:<repository>:<commit>:<artifact revision>` — derived from what is being deployed, never from
the clock. It is the workflow ID, so a replayed event (a retried webhook, a duplicate delivery)
addresses the same deployment: the second submission starts nothing, says so, and reports the earlier
execution's outcome. Measured: replay exits 0 and the server holds exactly one execution.

A change pinned to an older artifact revision is a different deployment ID, which is what you want:
re-deploying an older revision is a new deployment of an old artifact, and it says so in its name.

## The reviewed-bytes check, in two halves

| Check | Compares |
|---|---|
| `ArtifactsInCommit` | the manifest against the commit, then each artifact's recorded hash against the artifact's bytes in that commit |
| `ChangeFromManifest` | each artifact on disk against the manifest's recorded hash |

Together they pin the on-disk bytes to the commit, and neither is sufficient alone. The history here
matters: the first version compared only the artifacts, so **a rewritten manifest deployed happily** —
every check compared the manifest with something else and nothing compared the manifest with the
commit. The manifest is now pinned first, because it is the document that says which bytes were
reviewed.

## What this does not cover

- **No HTTP receiver.** The entry point takes the raw payload and the signature header, which is
  exactly what a receiver would hand it; the receiver itself (a listener that reads
  `X-Hub-Signature-256` off the request) is not written. Running it from a terminal is a
  demonstration path, not the delivery path.
- **The change still comes from the repository inventory, not from NetBox.** The plan's use case
  defines the change in NetBox; the platform-backed inventory is the RAM-gated half of the work, so
  the source of truth is `inventory/fabric-a.yaml` and the entry point does not care which system
  produced it.
- **No Batfish and no pyATS.** The plan lists pre-change analysis and parser checks; neither is
  implemented, and nothing here claims they passed. What runs instead is the inventory validator
  (`network/ansible/render.py`), the change validator in the rollout engine, the reviewed-bytes
  check, and the drift baseline.
- **One change at a time is enforced per device, not per fabric.** The deployment identity makes
  replays safe; the *lease* makes two different deployments safe. A rollout takes `/srv/vdc/leases`
  for every device it will touch before it reads one, and releases them when it is done, so two
  deployments with different IDs and the same devices cannot interleave commands on a switch. What is
  *not* enforced: a change whose device set only partly overlaps, or two changes that would each be
  fine on their own but together are not (the lease is exclusion, not conflict detection), and a TTL
  of 15 minutes means a rollout that dies wedges the fabric until then, unless an operator clears it.
  The narrow window is recorded in `internal/lease/lease.go`: two processes taking over the *same
  expired* lease at the same instant can both proceed.
- **No metrics or dashboard.** The deployment record is JSON on stdout and the workflow history is in
  Temporal; there is no exported metric for "deployments refused", "deployments failed", or "time to
  converge".
- **The management-connectivity-loss drill is not done.** The plan asks for it explicitly ("do not
  assume rollback commands can reach an unreachable device"); a paused device is the reversible way
  to do it here, and it has not been run yet.
