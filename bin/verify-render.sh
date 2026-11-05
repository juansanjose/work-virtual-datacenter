#!/usr/bin/env bash
# Prove the rendering path: determinism, validation, diffs, and that the rendered
# configuration actually IS the running fabric.
#
# Why each check exists:
#   1. Determinism is the whole basis for treating an artifact diff as an intent diff.
#   2. Validation has to fail on bad addressing BEFORE anything reaches a device, and
#      it has to name the field.
#   3. A change in the inventory has to show up as a change in the artifact.
#   4. The rendered config has to match what the devices are actually running, judged
#      by the device's own significance rule (`vdc drift check`). A template that
#      renders plausible-looking configuration is worthless if it does not reproduce
#      the fabric.
#
# Usage: bin/verify-render.sh [inventory]
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
PY=/root/.venvs/netlab/bin/python
INV="${1:-inventory/fabric-a.yaml}"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

pass=0
fail=0
ok()   { printf '  PASS  %s\n' "$1"; pass=$((pass+1)); }
bad()  { printf '  FAIL  %s\n' "$1"; fail=$((fail+1)); }
head1() { printf '\n=== %s ===\n' "$1"; }

# Build AND restart first: check 5 judges the running fabric with ./bin/vdc for drift
# and the worker owns the activities that verify a restore. A stale binary in either
# place silently judges the fabric with an older rule. Measured: this script first
# reported six false drifts per device after the significance rule changed, and a stale
# worker later reported a successful restore as failed and quarantined a healthy device.
head1 "0. build the CLI and restart the worker the device checks use"
if make deploy-worker >/dev/null 2>&1; then ok "bin/vdc rebuilt and vdc-worker restarted"; else bad "make deploy-worker failed"; fi

head1 "1. determinism: the same inventory renders byte-identical artifacts"
"$PY" network/ansible/render.py --inventory "$INV" --out "$TMP/a" >/dev/null || bad "render run 1 failed"
"$PY" network/ansible/render.py --inventory "$INV" --out "$TMP/b" >/dev/null || bad "render run 2 failed"
if diff -r "$TMP/a" "$TMP/b" >/dev/null 2>&1; then
  ok "two renders are identical ($(find "$TMP/a" -type f | wc -l) files)"
else
  bad "two renders differ:"; diff -r "$TMP/a" "$TMP/b" | head -10
fi

head1 "2. invalid addressing must fail, name the field, and render nothing"
sed 's|ipv4: 10.1.0.1/30|ipv4: 10.1.1.1/30|' "$INV" > "$TMP/bad-address.yaml"
out="$("$PY" network/ansible/render.py --inventory "$TMP/bad-address.yaml" --out "$TMP/bad" 2>&1)"
rc=$?
if [ "$rc" -eq 3 ]; then ok "exited 3 (invalid)"; else bad "expected exit 3, got $rc"; fi
grep -q 'outside pools.underlay' <<<"$out" && ok "named the pool violation" || bad "did not name the pool violation"
grep -q 'not addresses on the same subnet' <<<"$out" && ok "named the link mismatch" || bad "did not name the link mismatch"
if [ -d "$TMP/bad" ]; then bad "rendered artifacts despite invalid input"; else ok "rendered nothing"; fi

head1 "3. a change in the inventory appears as a change in the artifact"
sed 's|description: s1 -> s2 \[external\]|description: s1 -> s2 [drill]|' "$INV" > "$TMP/changed.yaml"
"$PY" network/ansible/render.py --inventory "$INV" --out "$TMP/c1" >/dev/null
"$PY" network/ansible/render.py --inventory "$TMP/changed.yaml" --out "$TMP/c2" >/dev/null
d="$(diff "$TMP/c1/fabric-a/s1.conf" "$TMP/c2/fabric-a/s1.conf")"
if [ "$(grep -c '^[<>]' <<<"$d")" -eq 2 ]; then
  ok "exactly one line changed:"; sed 's/^/        /' <<<"$d"
else
  bad "expected one changed line, got:"; sed 's/^/        /' <<<"$d"
fi
if diff -q "$TMP/c1/fabric-a/s2.conf" "$TMP/c2/fabric-a/s2.conf" >/dev/null; then
  ok "the other device's artifact is untouched"
else
  bad "a change to s1's inventory changed s2's artifact"
fi

head1 "4. --check reports staleness instead of writing"
"$PY" network/ansible/render.py --inventory "$INV" --out "$TMP/c1" >/dev/null
"$PY" network/ansible/render.py --inventory "$INV" --out "$TMP/c1" --check >/dev/null && ok "--check on fresh artifacts exits 0" || bad "--check on fresh artifacts was not 0"
"$PY" network/ansible/render.py --inventory "$TMP/changed.yaml" --out "$TMP/c1" --check >/dev/null 2>&1
[ $? -eq 2 ] && ok "--check on stale artifacts exits 2" || bad "--check on stale artifacts did not exit 2"

head1 "4b. staleness is about the inventory's data, not its bytes"
# A hand-written inventory carries comments and key order, and those are not data. Rewording one must not
# invalidate a rendered configuration that did not change; changing a value must. Both halves are asserted,
# and the mutation is verified before it is judged, because a replace that silently does nothing would make
# this section pass while testing the other case.
cp "$INV" "$TMP/inv.keep"
printf '\n# a comment: not data, so not a reason to re-render\n' >> "$INV"
if "$PY" network/ansible/render.py --inventory "$INV" --out "$TMP/c1" --check >"$TMP/rc.txt" 2>&1; then
  if grep -q "manifest needs refreshing" "$TMP/rc.txt"; then
    ok "a comment-only change exits 0 and says the manifest needs refreshing"
  else
    bad "a comment-only change exited 0 but said nothing about the manifest"; sed 's/^/        /' "$TMP/rc.txt"
  fi
else
  bad "a comment-only change was reported as stale: comments are not data"; sed 's/^/        /' "$TMP/rc.txt"
fi
python3 - "$INV" <<'MUTATE'
import pathlib, sys, yaml
p = pathlib.Path(sys.argv[1]); text = p.read_text()
old = "      - 10.0.0.1/32\n"
assert text.count(old) == 1, f"expected one advertise line, found {text.count(old)}"
p.write_text(text.replace(old, old + "      - 10.1.0.0/30\n", 1))
d = yaml.safe_load(p.read_text())
got = next(n["advertise"] for n in d["nodes"] if n["name"] == "s1")
assert len(got) == 2, f"the mutation did not take: s1 advertises {got}"
MUTATE
"$PY" network/ansible/render.py --inventory "$INV" --out "$TMP/c1" --check >"$TMP/rc2.txt" 2>&1
[ $? -eq 2 ] && ok "a value change is still stale (exit 2), mutation verified first" || {
  bad "a value change was not reported as stale"; sed 's/^/        /' "$TMP/rc2.txt"; }
cp "$TMP/inv.keep" "$INV"
"$PY" network/ansible/render.py --inventory "$INV" --out "$TMP/c1" --check >/dev/null 2>&1 \
  && ok "restoring the inventory returns --check to 0" || bad "--check is not 0 after the inventory was restored"

head1 "5. the rendered configuration IS the running fabric"
# Install the rendered config as the intended state, then let the device-side drift
# check judge it. This is the check that matters: if the template and the device
# disagree by even one significant line, drift is non-zero here.
"$PY" network/ansible/render.py --inventory "$INV" --out artifacts --intended-dir /srv/vdc/intended --install \
  | sed 's/^/        /'
if ./bin/vdc drift check >"$TMP/drift.txt" 2>&1; then
  ok "vdc drift check reports no drift against the rendered configuration"
else
  bad "the rendered configuration does not match the devices:"; sed 's/^/        /' "$TMP/drift.txt"
fi

echo
printf 'rendering: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ] || exit 1
