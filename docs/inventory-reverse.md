# The inventory path in reverse

`docs/inventory.md` covers what the inventory holds. This covers the direction it was missing.

## The gap

Rendering already reads NetBox: `bin/netbox-inventory.sh` derives `artifacts/netbox/inventory.json`, and
`make render-from-netbox` drives the fabric from it. The hand-written YAML fixture `inventory/fabric-a.yaml`
did not. Everything else reads *that* file: the Go engine resolves device names and addresses from it, the
renderer's default path renders from it, and the drift baseline is measured against its artifacts. So a NetBox
edit left the file every other path reads saying the old thing, and nothing said so.

## What closes it

    bin/netbox-to-inventory.sh --check                  exit 1 if the file and the database disagree
    bin/netbox-to-inventory.sh --write                  rewrite the file from the database
    bin/netbox-to-inventory.sh --write --out /tmp/x.yaml   write elsewhere, leaving the repo alone

`--check` reads through `bin/netbox-inventory.sh`, so there is one reader and one snapshot: what it compares
is the inventory that reader derived, and it prints the revision. When the two disagree it does not say
"differs", it names every leaf: `.nodes[0].advertise[len]: file=1 netbox=2`.

`bin/verify-inventory-reverse.sh` is the proof. It is built around the pair of failures it can produce: it
edits NetBox through the API and requires the check to fail, then reverts the edit and requires the check to
fail in the other direction, on the file that actually moved. A comparison that cannot report a difference is
not evidence. 20 checks, and the run is in `docs/evidence/vdc-inventory-reverse.txt`.

## Why `--out` exists

The fixture is hand-written and carries documentation a regenerate cannot preserve: 2635 bytes of file against
1085 bytes of data. The first version of the drill regenerated the repo's file in place, which cost seven
inline comments and two section comment blocks. That is the wrong trade for a check, so every write in the
drill goes to a scratch path and is compared as **data**, and the drill asserts at the end that the repo's
fixture is byte-identical to its baseline and that git reports no change to it.

A human who decides the database should win still runs `--write` against the repo's file. It prints the
field-level difference first, so a change worth commenting can be landed by hand from that diff instead, and
it keeps the file's leading comment block either way.

## The finding: the manifest keys on the file's bytes, not its meaning

Regenerating the fixture from an unchanged database produced the same data and different bytes, and
`make render-check` reported:

    s1: artifact up to date (artifacts/fabric-a/s1.conf)
    s2: artifact up to date (artifacts/fabric-a/s2.conf)
    manifest is stale (artifacts/fabric-a/manifest.json)

`render.py` records the manifest's input as `sha256` of the inventory **file's raw bytes** and the revision as
`<git revision>+<first 12 of that hash>`. Comments and key order are not the data, so a data-identical
regeneration still invalidates the manifest, while the rendered configuration does not change by a byte.

That is defensible for the deploy path, which pins the reviewed bytes rather than their meaning. It is worth
knowing for the other direction too: a regeneration that changes no configuration still needs a re-render and
a commit. It is recorded here rather than silently fixed, because changing it would change what the deploy
path pins.

## Not shown

The drill edits one field (a device's advertised prefixes) and the agreement check then covers every field
the inventory carries, so the round trip is asserted wholesale but exercised on one edit. Nothing re-checks
the fixture on a schedule. And the Go engine was not re-run against a regenerated fixture, only the renderer
whose check is asserted here.
