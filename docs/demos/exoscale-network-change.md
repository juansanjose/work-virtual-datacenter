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

**C. The same fabric, with NetBox as the source of truth** (`bin/verify-netbox-source.sh`,
`docs/evidence/vdc-netbox-source.txt`):

| Link | Value |
|---|---|
| Source of truth | NetBox's REST API: devices, interfaces, addresses, prefixes and the cable, plus a config context for the fabric-wide decisions and a JSON custom field for the per-device facts |
| Snapshot | `artifacts/netbox/snapshot.json` — counts, `newest_object_change`, and the hash of the inventory it describes |
| Input revision | `netbox/20261104T183223+1bbe8ff98e87` |
| Derived inventory | `artifacts/netbox/inventory.json`, hashed by the reader and re-checked on write |
| Equivalence | identical to `inventory/fabric-a.yaml` field for field (0 differences) |
| Rendered result | `80f720a6c5ab…` (s1) and `cb6d08b0b78c…` (s2) — the same bytes as A and B produce |
| Intended state | `make render-from-netbox` installs it from NetBox; the renderer reports the intended state already matches and `vdc drift check` stays clean |
| Positive control | changing s1:Ethernet0's description in NetBox changes the derived inventory *and* the rendered artifact, and reverting restores both; the devices' running configurations are byte-identical throughout |

C is why "the source of truth" is not a figure of speech here: the same change engine, reading NetBox
instead of the YAML file, produces the reviewed bytes and can install the baseline the drift check uses.

**D. A routing-policy change authored in NetBox, applied and verified at the peer**
(`bin/netbox-routing-policy-drill.sh`, `docs/evidence/vdc-netbox-routing-policy.txt`, 12 checks):

| Step | What happened |
|---|---|
| Author | `platform/netbox/set-advertise.py s1 10.0.0.1/32 10.1.0.0/30` — the change is made through NetBox's API, not by editing a device or a file |
| Snapshot | `netbox/20261104T190121+bc44718e98e4`, recorded in `artifacts/netbox/snapshot.json` |
| Render | the artifact for s1 gains `network 10.1.0.0/30` (19 → 20 significant lines); `render-from-netbox` installs the intended state from the same inventory |
| Change file | `vdc change-from-artifact --manifest artifacts/netbox-render/fabric-a/manifest.json` → `changes/rendered-netbox-policy.yaml`, change `fabric-a/rendered-1d36163-bc44718e98e4` |
| Rollout | canary s1 (20 commands) → all assertions hold → staged s2 → complete |
| Peer | s2's BGP table: `*>  10.1.0.0/30   10.1.0.1(s1)  0  0 65001 i` — the datapath, not the session state |
| Revert | authoring the old advertisement in NetBox, re-deriving, re-rendering and rolling out removes it: s2 no longer has the prefix, and drift is clean |

This is the plan's use case 1 in the form it asks for: the change is defined in the inventory system,
the input revision is snapshotted, the artifact is reviewable, and the result is verified where it
matters.

The drill found a real defect on its first run, which is why it exists: NetBox refused every API write
to the device with `the specified IP address (192.168.121.101/24) is not assigned to this device`,
because the seed had written `oob_ip` straight to the ORM and bypassed that validation. The seed now
gives each device a `mgmt_only` port carrying the management address, which is both valid by NetBox's
own rules and the same shape the Nautobot profile has to use.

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

- The change is defined in the repository inventory, and the chain can also read it from NetBox
  (`bin/netbox-inventory.sh`, proved equivalent with a positive control). The direction is still
  fixture -> NetBox: `inventory/fabric-a.yaml` is what the repository commits and NetBox is seeded from
  it. Authoring in NetBox and generating the fixture for review is the step that would make NetBox
  upstream rather than a mirror, and it is not done.
- No Batfish pre-change analysis and no pyATS parser checks; the validator, the provenance check and
  the drift baseline are what run instead.
- The PR/commit narrative here is the lab's own git history: the merge-triggered entry point was
  proved with crafted signed events (`bin/webhook-event.py`), not by an actual GitHub webhook
  delivery, because there is no receiver.
- The management-connectivity-loss drill is not done.
- Concurrency between two different deployments of the same devices *is* guarded now, by the fabric
  lease (`internal/lease`, `vdc lock`, 19 checks in `bin/verify-lease.sh`): a rollout takes the lease
  before it reads a device and a second deployment refuses to start without it. The narrow window is
  documented rather than hidden: two processes that take over the *same expired* lease in the same
  instant can both proceed.
