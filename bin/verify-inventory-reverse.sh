#!/usr/bin/env bash
# The inventory path in reverse: NetBox -> inventory/fabric-a.yaml, proven both ways.
#
#   bin/verify-inventory-reverse.sh
#
# The point of this script is the pair of failures it can produce. A check that only asserts "the file matches
# the database" passes on a file nobody has edited and a database nobody has touched. So it edits the database
# first and requires the check to fail, then reverts the edit and requires it to fail again in the other
# direction. A comparison that cannot report a difference is not evidence.
#
# Rendering already reads NetBox, so this is the half that was missing: the hand-written YAML fixture, which
# the Go engine, the renderer's default path and the drift baseline all read.
#
# Every write in this drill goes to a scratch path, not to the repo's fixture. The fixture is hand-written and
# carries documentation a regenerate cannot preserve, so proving the write path must not cost that: the writes
# are compared as data, and the repo's file is asserted untouched at the end.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
export KUBECONFIG=/root/kube/existing-cluster.conf   # pinned: an inherited lab KUBECONFIG would point at k3s
FIXTURE=inventory/fabric-a.yaml
SCRATCH=/srv/vdc/inventory-generated.scratch.yaml
BACKUP=/srv/vdc/inventory-fixture.baseline.yaml
NS=netbox
PASS=0
FAIL=0

pass() { printf '  PASS  %s\n' "$*"; PASS=$((PASS + 1)); }
fail() { printf '  FAIL  %s\n' "$*"; FAIL=$((FAIL + 1)); }
say()  { printf '        %s\n' "$*"; }

pod_ready() {
  kubectl -n "$NS" get pods -l app=netbox --field-selector=status.phase=Running \
    -o jsonpath='{.items[?(@.status.containerStatuses[0].ready==true)].metadata.name}' 2>/dev/null | grep -q .
}
netbox_python() {  # netbox_python <script.py> [args...]
  local script="$1"; shift
  local pod
  pod=$(kubectl -n "$NS" get pods -l app=netbox --field-selector=status.phase=Running \
    -o jsonpath='{.items[?(@.status.containerStatuses[0].ready==true)].metadata.name}' 2>/dev/null | awk '{print $1}')
  kubectl -n "$NS" cp "$script" "$pod:/tmp/$(basename "$script")" -c netbox >/dev/null
  kubectl -n "$NS" exec "$pod" -c netbox -- /opt/netbox/venv/bin/python "/tmp/$(basename "$script")" "$@" 2>&1
}
check()     { bin/netbox-to-inventory.sh --check 2>&1; }
check_out() { bin/netbox-to-inventory.sh --check --out "$1" 2>&1; }
advertise_of() {  # advertise_of <file> <device>
  python3 - "$1" "$2" <<'ADVERTISE_READ'
import sys, yaml
d = yaml.safe_load(open(sys.argv[1]))
if d is None:
    print("")   # an empty or missing document has no advertise line
else:
    print(" ".join(next(n["advertise"] for n in d["nodes"] if n["name"] == sys.argv[2])))
ADVERTISE_READ
}
fixture_untouched() { git diff --quiet -- "$FIXTURE"; }

mkdir -p "$(dirname "$SCRATCH")"
rm -f "$SCRATCH"

echo "== 1. preconditions =="
pod_ready && pass "a NetBox pod is ready to be read" || { fail "no ready NetBox pod"; echo; echo "inventory reverse: $PASS passed, $FAIL failed"; exit "$FAIL"; }
[ -f "$FIXTURE" ] && pass "$FIXTURE exists" || fail "$FIXTURE is missing"

# What the fixture says s1 advertises, so the drill can put it back exactly.
# next(...) selects the node's list of prefixes and join() walks that list: joining the generator directly
# passes the list itself to join, which fails with "expected str instance, list found" and silently yields an
# empty value, after which the drill edits nothing and reverts nothing.
s1_original=$(advertise_of "$FIXTURE" s1)
say "s1 currently advertises: $s1_original"
[ -n "$s1_original" ] && pass "the fixture's s1 advertise value was read (so the drill can restore it)" || fail "could not read s1's advertised prefixes from the fixture"

echo "== 2. the write path, into a scratch file =="
if bin/netbox-to-inventory.sh --write --out "$SCRATCH" >/tmp/inv-write.log 2>&1; then
  pass "the writer produced $SCRATCH from NetBox"
  grep -o '([0-9]* bytes of data, [0-9]* header lines kept)' /tmp/inv-write.log | sed 's/^/        /' || true
else
  fail "the writer failed:"; sed 's/^/          /' /tmp/inv-write.log
fi
if python3 -c "
import yaml, sys
a = yaml.safe_load(open('$FIXTURE')); b = yaml.safe_load(open('$SCRATCH'))
sys.exit(0 if a == b else 1)" 2>/dev/null; then
  pass "the generated file is identical to the hand-written fixture as data, comments aside"
  say "$(printf 'hand-written %s bytes, generated %s bytes: the difference is documentation' \
        "$(stat -c %s "$FIXTURE")" "$(stat -c %s "$SCRATCH")")"
else
  fail "the generated file differs from the hand-written fixture as data, which is the claim this repo makes"
fi
fixture_untouched && pass "the repo's fixture was not written to" || fail "the drill wrote to the repo's fixture"

echo "== 3. baseline: the file and the database agree =="
if check >/tmp/inv-check.log 2>&1; then pass "$(grep -o 'in agreement: .*' /tmp/inv-check.log | head -1)"; else fail "the fixture does not match NetBox before the drill:"; sed 's/^/          /' /tmp/inv-check.log; fi
cp -f "$FIXTURE" "$BACKUP"
if cmp -s "$FIXTURE" "$BACKUP"; then pass "the drill's baseline is taken from the current fixture"; else fail "could not take a baseline copy of the fixture"; fi

echo "== 4. the positive control: author a change in NetBox, and the check must notice =="
changed="$s1_original"
case "$s1_original" in
  *10.0.0.1/32*) changed="$s1_original 10.1.0.0/30" ;;
  *) changed="10.0.0.1/32" ;;
esac
netbox_python platform/netbox/set-advertise.py s1 $changed | sed 's/^/        /'
if check >/tmp/inv-check2.log 2>&1; then
  fail "the file still matches after NetBox was edited: the comparison cannot see a change"
else
  pass "the check reports the fixture as stale after a NetBox edit"
  say "$(grep -m1 -E 'difference\(s\)' /tmp/inv-check2.log)"
  grep -m1 "advertise" /tmp/inv-check2.log | sed 's/^/        /'
fi

echo "== 5. the write follows the database, and the repo does not move =="
if bin/netbox-to-inventory.sh --write --out "$SCRATCH" >/tmp/inv-write2.log 2>&1 && check_out "$SCRATCH" >/dev/null 2>&1; then
  pass "the regenerated scratch file matches the edited database"
else
  fail "the write did not follow the database"; sed 's/^/          /' /tmp/inv-write2.log
fi
if advertise_of "$SCRATCH" s1 | grep -q 10.1.0.0/30; then
  pass "the authored change is in the generated file, not only in the database"
else
  fail "the authored change never reached the generated file"
fi
if make render-check >/tmp/inv-render.log 2>&1; then
  pass "the repo's rendered artifacts are untouched by the drill (make render-check exits 0)"
else
  say "render-check output:"; tail -4 /tmp/inv-render.log | sed 's/^/          /'
  fail "the drill disturbed the repo's artifacts"
fi

echo "== 6. the other direction: revert the database, and the file that moved is now the stale one =="
netbox_python platform/netbox/set-advertise.py s1 $s1_original | sed 's/^/        /'
# The scratch file is the one holding the authored value, so it is the one that must now be reported stale.
# Asking the repo's fixture instead would be asking the wrong question: it never moved, so it still agrees.
if check_out "$SCRATCH" >/tmp/inv-check3.log 2>&1; then
  fail "the file that held the authored change still matches after the revert: the comparison cannot see a revert"
else
  pass "the file that held the authored change is reported stale after the revert, so the comparison tracks the database in both directions"
  grep -m1 "advertise" /tmp/inv-check3.log | sed 's/^/        /'
fi
if check >/dev/null 2>&1; then
  pass "and the repo's fixture, which the drill never moved, agrees with the database again"
else
  fail "the repo's fixture disagrees with the database after the revert, and nothing wrote to it"
fi

echo "== 7. running the whole drill leaves no residue =="
cp -f "$SCRATCH" "$SCRATCH.first" 2>/dev/null || true
if bin/netbox-to-inventory.sh --write --out "$SCRATCH" >/tmp/inv-write3.log 2>&1; then
  pass "the writer runs again without error"
else
  fail "the final write failed"
fi
if check >/dev/null 2>&1; then pass "and it still agrees with NetBox"; else fail "final agreement check failed"; fi
if cmp -s "$FIXTURE" "$BACKUP"; then
  pass "the repo's fixture is byte-identical to its baseline after the whole drill"
else
  fail "the repo's fixture differs from its baseline after the drill:"
  diff "$BACKUP" "$FIXTURE" | head -8 | sed 's/^/          /'
fi
fixture_untouched && pass "git still reports no change to the fixture" || fail "the fixture shows as modified in git"
if make render-check >/tmp/inv-render2.log 2>&1; then
  pass "the renderer still accepts the fixture (make render-check exits 0)"
else
  say "render-check output:"; tail -4 /tmp/inv-render2.log | sed 's/^/          /'
  fail "the renderer refuses the fixture after the drill"
fi

echo "== 8. what the source of truth gets is exactly what it was =="
if netbox_python platform/netbox/to_inventory.py >/dev/null 2>&1; then
  pass "the reader still derives a complete inventory, so the drill damaged nothing"
else
  fail "the reader now refuses: the drill left NetBox in a state it cannot read"
fi
say "s1 advertises: $(advertise_of "$FIXTURE" s1)"

echo
echo "inventory reverse: $PASS passed, $FAIL failed"
exit "$FAIL"
