# Rendering: from the inventory to the device

`inventory/fabric-a.yaml` is the source of truth. `network/ansible/templates/frr.conf.j2`
is the only place a line of device configuration is written. `network/ansible/render.py`
validates the inventory and renders it, and what it writes is both a reviewable artifact
and the intended state that `vdc drift check` compares the devices against.

```bash
/root/.venvs/netlab/bin/python network/ansible/render.py \
  --inventory inventory/fabric-a.yaml --out artifacts \
  --intended-dir /srv/vdc/intended --install

make render            # the same, as a target
make render-check      # do not write: exit 2 if the artifacts are stale
make verify-render     # prove determinism, validation, diffs, staleness and faithfulness
```

Exit codes: `0` fine, `2` the artifacts are stale relative to the inventory (`--check`),
`3` the inventory is invalid and nothing was rendered.

## What the artifact is

`artifacts/<fabric>/<device>.conf` plus `artifacts/<fabric>/manifest.json`. The manifest
records the input revision (the last commit that touched the inventory, joined with the
inventory's **data** hash) and a sha256 per artifact. The rendered configs and the manifest
are tracked in git on purpose: a rendered configuration is the reviewable artifact, and the
diff in a pull request is the review.

The inventory is recorded **two ways**, because they answer different questions:

- `inventory.sha256` is the hash of the file's **bytes**, which is what the deploy path pins
  when it asks which bytes were reviewed;
- `inventory.data_sha256` is the hash of what the inventory **means** (its parsed structure,
  canonically serialised), and it is what staleness is judged on.

Comments, indentation and key order are not data. A hand-written inventory carries all three,
so rewording a comment does not invalidate a rendered configuration that did not change: that
run exits 0 and reports that the manifest needs refreshing, because its byte record is out of
date. Changing a value still makes the artifacts stale and exits 2. `bin/verify-render.sh`
asserts both halves, with the mutation verified before it is judged.

Determinism is deliberate and enforced by the proof script:

- no timestamps anywhere inside the artifact tree (the renderer touches
  `artifacts/**/.lastmod` for make-style callers, and that file is ignored);
- the manifest records paths relative to the artifact tree and the inventory path as the
  caller wrote it, never an absolute host path.

Measured: the manifest originally held the absolute output path, so rendering the same
inventory into two directories produced two different manifests. That is exactly the kind
of thing that makes an "artifact diff" meaningless, so it is now part of the proof.

## What validation catches

Every problem is reported at once, and nothing is rendered if any is found:
missing top-level keys or fabric-wide options; overlapping address pools; a device address
outside its pool; a loopback that is not a /32; a router ID that is not the device's
loopback; duplicate device names, router IDs, ASNs or interface addresses; an interface
mask that is not a /30, /31 or /32; an advertised prefix that the device does not own or
that lies outside the loopback pool; a neighbor that is not any device's interface address
in the inventory; a neighbor whose ASN disagrees with the device that holds that address; a
neighbor on a different subnet; and a one-way peer (this fabric is a symmetric eBGP mesh).
IPv6 is rejected rather than half-supported.

The check that matters most is cross-device: a neighbor address must belong to a real
device in the same inventory, and that device must list us back. A per-device-only
validator would happily render a config pointing at nothing.

## The significance rule is shared

Comparing a rendered config with a running config needs one definition of "the same
configuration". It lives in `internal/devices` and both the restore verification and the
drift check use it: blank lines, comments, the trailing `end`, vtysh's banner and FRR's own
build lines (`frr version`, `frr defaults`, `zebra nexthop-group keep`,
`service integrated-vtysh-config`, `ip/ipv6 nht resolve-via-default`) do not count.

FRR's build lines are in the running config but are not configuration this repository
manages, so counting them would make an FRR upgrade look like a configuration change and
would make a rendered config differ from a device forever. Two implementations of this
rule would guarantee that the restore verification and the drift check disagree, so there
is one.

## What applying looks like

The rendered config becomes intended state; drift then reports the difference between the
device and the inventory, and the difference is applied by the same restore path the
rollout engine uses:

```bash
make render                                   # inventory -> artifact -> intended state
./bin/vdc drift check                         # exit 2: the device does not match yet
./bin/vdc drift check --publish               # put it on the event path
./bin/vdc react --max 1                       # automatic: bounded remediation
./bin/vdc remediate --device s1               # manual: same workflow, not deduplicated
./bin/vdc drift check                         # exit 0: applied and verified
```

`vdc remediate` exists because of a measured interaction: the drift event's dedupe key is
derived from the observation, so after an operator clears a quarantine the identical drift
deduplicates against the event that already failed and the automatic path cannot restart
it. See `docs/events.md`.

## Limits, stated plainly

- **Jinja2, but not Ansible yet.** The plan says "Ansible/Jinja2 rendering". This is Jinja2
  driven by a Python script (run with the netlab virtualenv's interpreter, which is where
  jinja2 and ansible-core live). There are no Ansible playbooks and no Ansible inventory
  generated from this file, and the device I/O is still the Go driver's `docker exec` +
  vtysh path. Ansible becomes the interesting choice once a device with real SSH and a
  structured API is in scope; note that the netlab SONiC nodes do listen on `:22` with an
  `admin` user, so a Netmiko path is testable here and is the next step on this track.
- **No inventory platform.** No NetBox or Nautobot yet; the source of truth is a file in
  the repository. That is the RAM-gated half of the platform work, so this track is built
  so an API-backed loader can replace the file without changing the template or the
  validator's meaning.
- **No Batfish and no pyATS.** Nothing here claims a pre-change analysis or a parser-based
  state check has run; they are not implemented.
- **One fabric, one device kind, IPv4.** Fabric A, SONiC/FRR, IPv4.
- **Both directions exercised end to end.** An interface description (a changed value) and a BGP
  prefix advertisement that was deployed and then withdrawn by the rendered artifact itself
  (`docs/evidence/vdc-artifact-change.txt`, `docs/evidence/vdc-reconcile.txt`). The engine
  reconciles a configuration step against the device, so the artifact is the source of truth for
  what to add and for what to take away; the rules for what may be negated, and why they are that
  narrow, are in `docs/rollout.md`.
