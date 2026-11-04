# Operating mode: how this work continues without being asked

Written down because the same questions kept arriving at the end of every turn ("which one next?"), and
because a plan that needs a human to choose the next step stalls whenever the human is asleep.

## The rule

1. Read `docs/plan-status.md` and take the top item under **Next** that is not gated.
2. Do it end to end, in this order: build it, make it verifiable by a `bin/verify-*.sh` script, capture
   the output in `docs/evidence/`, document what it does and what it does **not** do, then commit and
   push, and check the remote SHA against local HEAD with `gh api`.
3. Update the row in `docs/plan-status.md`.
4. Only then end the turn. Never end a turn by asking which step to take next.

`PLAN.md` is the scope of record and is read once, not every turn. `docs/plan-status.md` is the digest.

## What that means in practice

- **Do without asking:** build and rebuild both fabrics, tear down and recreate the disposable lab VMs
  (110-113, 120-122), deploy and redeploy the profiles (NetBox, Nautobot, Peering Manager), run drills
  that change the lab fabric, install pinned and checksum-verified tools, write and re-write anything
  under this repository, commit and push to the private mirrors.
- **Stop and state the blocker, do not invent a workaround:** the RAM gate (VMs 101/102), anything that
  modifies the pre-existing cluster's existing releases, edits to `AGENTS.md`/`SOUL.md`, and any push
  to the public forks.
- **A blocker is reported with its measurement.** "Not enough RAM" is worth nothing; "a SONiC VS node
  costs 155 MB, so Fabric B fits in 7.9 GB, and the GPU stacks need 96 GB that VMs 101/102 hold" is
  actionable. Two of the last three blocked items turned out not to be blocked once measured.

## The standing conventions that make unsupervised work safe

- **Every claim has a script and a capture.** No row in `docs/plan-status.md` says something works
  without a `bin/verify-*.sh` and a `docs/evidence/*.txt` behind it.
- **Drills prove their own failure mode** (a positive control), because a check that cannot fail is
  worse than no check: it looks like evidence.
- **Idempotent by default.** Seeds use `get_or_create` on natural keys, deploy scripts take a lock and
  re-apply safely, snapshots are content-addressed so a re-read is not a diff.
- **State lives on the Proxmox pool** (`/srv/vdc`, `/srv/k8s`), never only in a container or a pod.
- **What runs is what is in git:** systemd units in `platform/systemd/`, manifests in `platform/`.
- **Failures are recorded in the docs**, including the ones caused by this agent. A repo that only
  contains successes is a repo nobody can trust.
- **Never fabricate output.** If a step could not be run, the doc says so; it does not describe what it
  would have printed.

## Making it run unattended

The agent can be woken on a schedule instead of by a person:

```
/loop 6h            # wake every six hours and continue
```

or a cron job with the same instruction: *read `docs/plan-status.md`, take the next ungated item, do it
end to end, update the file, commit and push.* Each wake-up starts from the current state, so pointing
it at the digest is enough.

Two things to keep in mind when running it that way: it will make commits without being watched, so
the private mirrors are the safety net rather than a review; and it will stop at the gated items above
rather than deciding for you that the GPU work is worth stopping VMs 101/102.

## Current autonomy settings on this host

- `approvals.mode off` — no approval prompt per command. The instruction-file gate (`AGENTS.md`,
  `SOUL.md`) is deliberately still on: those files steer every future session, so they get one click.
- Post-commit hooks push every repository here to its private mirror; `bin/sync.sh` catches strays.
- `vdc-nats`, `vdc-temporal`, `vdc-worker`, `vdc-fabric-routes` run under systemd, so the lab survives
  a re-login.