#!/usr/bin/env bash
# NetBox -> inventory/fabric-a.yaml, the direction that was missing.
#
#   bin/netbox-to-inventory.sh --check                 (default) exit 1 if the file and the database disagree
#   bin/netbox-to-inventory.sh --write                 rewrite the file from the database
#   bin/netbox-to-inventory.sh --write --out /tmp/x.yaml   write somewhere else, leaving the repo alone
#
# --out exists because the repo's fixture is hand-written and carries documentation a regenerate cannot
# preserve. Proving the write path therefore writes to a scratch file and compares it as data.
#
# Why this exists: rendering already reads NetBox (bin/netbox-inventory.sh -> artifacts/netbox/inventory.json,
# and make render-from-netbox drives the fabric from it). The hand-maintained YAML fixture did not, so the two
# could drift silently: edit NetBox and the file every other path reads still says the old thing, and nothing
# says so. This closes that, in the direction the fixture is written from.
#
# It reads through bin/netbox-inventory.sh, so there is one reader and one snapshot: whatever this compares or
# writes is the inventory that reader derived, and its revision is printed for review.
#
# On --write: the file's leading comment block is preserved, because it is documentation and regenerating
# would otherwise throw it away. Inline comments on individual values are NOT preserved, which is why --write
# prints the field-level difference first: a change worth commenting is worth landing by hand from that diff.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
# Pinned rather than inherited: a KUBECONFIG left exported by a lab session (the Lustre CSI evaluation runs a
# k3s cluster) would otherwise silently redirect this at the wrong cluster, and "no NetBox pod" is a confusing
# way to say "wrong cluster".
export KUBECONFIG=/root/kube/existing-cluster.conf
FIXTURE=inventory/fabric-a.yaml
DERIVED=artifacts/netbox/inventory.json

MODE=--check
OUT=""
while [ $# -gt 0 ]; do
  case "$1" in
    --check|--write) MODE="$1" ;;
    --out) shift; OUT="${1:-}" ;;
    -h|--help) sed -n '2,18p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) printf 'usage: %s [--check|--write] [--out PATH]\n' "$0" >&2; exit 2 ;;
  esac
  shift
done
if [ -n "$OUT" ]; then FIXTURE="$OUT"; fi   # write somewhere else than the repo's file, e.g. to prove the
                                           # write path without touching a hand-written file's comments

say() { printf '  %s\n' "$*"; }

say "1. reading the source of truth"
if ! bin/netbox-inventory.sh > /tmp/netbox-to-inventory.read 2>&1; then
  sed 's/^/    /' /tmp/netbox-to-inventory.read
  exit 1
fi
sed 's/^/    /' /tmp/netbox-to-inventory.read
[ -f "$DERIVED" ] || { say "the reader did not write $DERIVED"; exit 1; }

say "2. comparing $FIXTURE with what NetBox says"
MODE="$MODE" FIXTURE="$FIXTURE" DERIVED="$DERIVED" python3 - <<'PY'
import json, os, pathlib, sys
import yaml

mode = os.environ["MODE"]
fixture_path = pathlib.Path(os.environ["FIXTURE"])
derived = json.loads(pathlib.Path(os.environ["DERIVED"]).read_text())
# A fresh --out path does not exist yet, and reading it would fail; that is a write, not an error.
exists = fixture_path.exists()
fixture_text = fixture_path.read_text() if exists else None
fixture = yaml.safe_load(fixture_text) if exists else None

def walk(node, a, b, path=""):
    """Every leaf that differs, named by its path. A whole-document comparison would only say 'differs'."""
    out = []
    if isinstance(a, dict) and isinstance(b, dict):
        for key in sorted(set(a) | set(b)):
            if key not in a: out.append((f"{path}.{key}", "<absent>", b[key]))
            elif key not in b: out.append((f"{path}.{key}", a[key], "<absent>"))
            else: out += walk(node, a[key], b[key], f"{path}.{key}")
    elif isinstance(a, list) and isinstance(b, list):
        if len(a) != len(b):
            out.append((f"{path}[len]", len(a), len(b)))
        for i in range(min(len(a), len(b))):
            out += walk(node, a[i], b[i], f"{path}[{i}]")
    elif a != b:
        out.append((path, a, b))
    return out

# fixture is "a", netbox is "b": the message reads "the file says X, NetBox says Y".
diffs = walk(None, fixture, derived) if exists else []
if not exists:
    print(f"  {fixture_path} does not exist yet: writing it from the source of truth")
elif not diffs:
    print(f"  in agreement: {fixture_path} matches NetBox exactly as data "
          f"({len(fixture['nodes'])} nodes, {len(fixture.get('pools', {}))} pools)")
    sys.exit(0)

print(f"  {len(diffs)} difference(s) between the file and the source of truth:")
for path, was, now in diffs[:20]:
    print(f"    {path}: file={was!r} netbox={now!r}")
if len(diffs) > 20:
    print(f"    ... and {len(diffs) - 20} more")
if mode == "--check":
    print("  the fixture is stale relative to the database;"
          " run with --write to regenerate it, or land the change by hand from the diff above")
    sys.exit(1)

# --write: keep the leading comment block, replace everything after it.
lines = (fixture_text or "").splitlines(keepends=True)
kept = 0
for line in lines:
    if line.strip() == "" or line.lstrip().startswith("#"):
        kept += 1
    else:
        break
header = "".join(lines[:kept])
body = yaml.safe_dump(derived, sort_keys=False, default_flow_style=False, width=100)
fixture_path.write_text(header + body)
print(f"  wrote {fixture_path} from NetBox ({len(body)} bytes of data, {kept} header lines kept)")

# Read it back: a regenerated file that does not parse the way the database says is worse than a stale one.
reread = yaml.safe_load(fixture_path.read_text())
if reread != derived:
    print("  FAIL  the file written does not read back as the same data")
    sys.exit(1)
print("  and it reads back as the same data")
PY
rc=$?
say ""
[ "$rc" = "0" ] && say "revision: $(python3 -c 'import json;print(json.load(open("artifacts/netbox/snapshot.json"))["revision"])' 2>/dev/null)"
exit "$rc"
