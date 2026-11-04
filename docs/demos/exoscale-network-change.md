# Use case 1: a merged network change reaches the fabric, verified

This is the walkthrough the plan asks for, written against the artifacts this lab actually produced
rather than invented ones. Every identifier below came from the commands in
`docs/evidence/vdc-deploy-entry.txt` and `docs/evidence/vdc-artifact-change.txt`.

## The chain

Two drills produced the identifiers below, and they are kept separate because they are different
revisions. Every value came from `docs/evidence/vdc-artifact-change.txt` and
`docs/evidence/vdc-deploy-entry.txt`.

**A. The change itself** (add `10.1.0.0/30` to s1's advertisements, a prefix it holds so the
validator accepts it, then withdraw it again):

| Link | Value |
|---|---|
| Source of truth | `inventory/fabric-a.yaml` |
| Render | `make render` → `artifacts/fabric-a/{s1,s2}.conf` + `manifest.json` |
| Input revision | `83c35d1+83206745c410` (the last commit that touched the inventory, plus the inventory's sha256) |
| Change ID | `fabric-a/rendered-83c35d1-83206745c410` |
| Workflow ID | `vdc-rollout:fabric-a/rendered-83c35d1-83206745c410` (derived from the change ID) |
| Per-device result | `validate 2 step(s)` → `snapshot s1/s2` → `canary s1 applied 20 command(s)` → `canary-verify` → `staged s2 applied 19 command(s)` → `final-verify` → `rollout complete` |

The order the rollout enforces: validate, snapshot (the rollback baseline), canary one device, verify,
then the rest, then verify the whole fabric again.

**B. The merge-triggered entry point** (the same fabric at its committed revision):

| Link | Value |
|---|---|
| Commit | `d5a9b42e7277` (the tree the artifacts on disk came from) |
| Artifact revision | `83c35d1+536f31682ed6` |
| Artifact hashes | s1 `80f720a6c5ab…`, s2 `cb6d08b0b78c…`, 19 significant lines each |
| Change ID | `fabric-a/rendered-83c35d1-536f31682ed6` |
| Deployment ID | `deploy:juansanjose-virtual-datacenter:d5a9b42e7277:83c35d1-536f31682ed6` |
| Workflow | the deployment ID *is* the workflow ID, so a replayed event addresses the same deployment |
| Outcome | `applied`, then a replay: "already existed; nothing was started", one execution on the server |

The artifact hashes in B are the reviewed bytes: the entry point refuses to start unless the manifest
and every artifact on disk hash to what the commit contains.

## What the demo does

```bash
make render                                     # inventory -> artifact -> intended state
./bin/vdc change-from-artifact                  # artifact -> change, with verified provenance
./bin/vdc submit --change changes/rendered-<revision>.yaml     # or the entry point, below
./bin/vdc deploy --event EV.json --signature-file EV.sig --secret-file /srv/vdc/webhook-secret
```

and what it does not do: drive the rollout from a terminal, edit a device by hand, or decide for
itself that an event may deploy. There is no `ssh` and no `vtysh` in that sequence.

## Verified from the other side

The change is only interesting if the peer agrees, so the demo checks the device that did **not**
change:

```
s2 BGP table:   *>  10.1.0.0/30   10.1.0.1(s1)   0   0   65001 i
s2 session:     peer=10.1.0.1 state=Established rcvd=2 sent=3
drift check:    no drift
```

and the withdrawal of the same prefix, when the inventory changed back, was applied by the artifact
itself (the engine reconciles both directions): canary applied 24 commands instead of 19, the extra
five being the removal block that carries its own configuration context.

## The refusals, which are most of the value

An operator learns the system from what it refuses and why:

```
refused: pull request #42 is not merged; deployments come from merges
refused: pull request #42 targets "release-1", not "main"
refused: the event is a push to "refs/heads/topic", not to "refs/heads/main"
refused: superseded: the event names commit 000000000000 but the artifacts on disk come from
         d5a9b42e7277; re-render from the commit that merged them, or re-run the deployment
         for that commit
refused: artifacts/fabric-a/manifest.json differs from the version in commit d5a9b42e7277:
         the manifest on disk is not the reviewed one
(+ exit 2 when the fabric has already drifted from its baseline)
```

## Incident report: removing an advertised prefix failed at the session level

**What happened.** Removing a prefix from the inventory converged the artifacts and the intended
state, and the deployment that followed failed: `% Unknown command: no network 10.1.0.0/30`. The
removal had been issued at the global configuration level, and that statement only exists inside
`router bgp` → `address-family ipv4 unicast`.

**What the system did.** The apply failed loudly at the canary stage, nothing after it ran, the engine
rolled both devices back to their snapshots, and the rollback re-established the baseline assertions
("the fabric is serviceable"). Drift kept reporting the difference, so the failure did not hide as a
success.

**What recovery looked like.** Code, not an operator: removals now carry the chain of block openers
their line lives under, derived from the running configuration's indentation, and each removal block
begins with `end` + `configure terminal` so it starts from a known level. The same drill then applied
24 commands and the prefix was gone from both the device and the peer.

**Where automatic recovery stops.** At the rollback. A rollback that cannot reach a device is
reported as a failure, not as a successful rollback, and a device that keeps failing remediation is
quarantined after a bounded number of attempts with the reason recorded for a human. Nothing retries
forever, and nothing claims to have restored a device it could not reach.

## Honest gaps against the plan's use case

- The change is defined in the repository inventory, not in NetBox (the platform-backed inventory is
  RAM-gated), so the "PR approves an inventory revision" step is real but the source system is not
  NetBox yet.
- No Batfish pre-change analysis and no pyATS parser checks; the validator, the provenance check and
  the drift baseline are what run instead.
- The PR/commit narrative here is the lab's own git history: the merge-triggered entry point was
  proved with crafted signed events (`bin/webhook-event.py`), not by an actual GitHub webhook
  delivery, because there is no receiver.
- The management-connectivity-loss drill and the "conflicting change" serialization check are not
  done. Concurrency between two *different* deployments of the same devices is genuinely unguarded
  today, and saying so is more useful than pretending the workflow ID covers it.
