#!/usr/bin/env bash
# Prove the Python device adapter: it reaches the same devices over SSH, it agrees with the Go
# implementation where the two genuinely overlap, and its write path converges a real device.
#
# Why each check exists:
#   1. The comparison rule IS implemented twice (Python needs to judge a device over SSH without a
#      Go process in the path). Duplication is only acceptable with a check that fails when the two
#      disagree, which is what checks 2 and 3 are.
#   2. The transport is genuinely different: Go reads through `docker exec` (netlab's own path for
#      this device), Python reads through sshd. If both see the same configuration, the transports
#      agree too.
#   3. The plan is NOT duplicated: the adapter asks the Go driver for it (`vdc session`). Check 4
#      verifies that plumbing rather than an algorithm.
#   4. Applying is the dangerous direction, so it is exercised on the real fabric and then checked
#      from the other implementation.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
PY=/root/.venvs/netlab/bin/python
ADAPTER="network/ansible/device_ops.py"
INV="inventory/fabric-a.yaml"
TMP="$(mktemp -d)"

pass=0; fail=0
ok()  { printf '  PASS  %s\n' "$1"; pass=$((pass+1)); }
bad() { printf '  FAIL  %s\n' "$1"; fail=$((fail+1)); }
head1() { printf '\n=== %s ===\n' "$1"; }

# Injecting a line is how drift is made; always take it away again, even on failure.
cleanup() {
  for d in s1 s2; do
    docker exec "clab-netlab-$d" vtysh -c 'configure terminal' -c 'no ip route 10.1.0.0/30 Null0' \
      -c 'end' -c 'write memory' >/dev/null 2>&1
  done
  rm -rf "$TMP"
}
trap cleanup EXIT

diffs_only() { grep -oE '(missing|unexpected): .*' | sort; }

for d in s1 s2; do
  "$PY" "$ADAPTER" snapshot --device "$d" --out "$TMP/$d.running" >/dev/null || bad "snapshot $d failed"
done

head1 "1. the SSH transport reads the devices at all"
for d in s1 s2; do
  if grep -q 'router bgp' "$TMP/$d.running" 2>/dev/null; then
    ok "$d: a running configuration came back over SSH ($(grep -c . "$TMP/$d.running") lines)"
  else
    bad "$d: no running configuration over SSH"
  fi
done

head1 "2. both implementations agree when the devices are converged"
go_out=$(./bin/vdc drift check 2>&1); go_rc=$?
py_out=0
for d in s1 s2; do
  "$PY" "$ADAPTER" verify --device "$d" --intended "/srv/vdc/intended/$d.conf" >/dev/null 2>&1 || py_out=$?
done
[ "$go_rc" -eq 0 ] && [ "$py_out" -eq 0 ] && ok "go=silent, python=clean" || bad "disagreement while converged: go rc=$go_rc py rc=$py_out"

head1 "3. both report the SAME drift, line for line, when a device drifts"
# A stray advertisement and a stray static route: two removals, in two different blocks.
docker exec clab-netlab-s2 vtysh -c 'configure terminal' -c 'ip route 10.1.0.0/30 Null0' -c 'end' -c 'write memory' >/dev/null 2>&1
docker exec clab-netlab-s2 vtysh -c 'configure terminal' -c 'router bgp 65002' -c 'address-family ipv4 unicast' -c 'network 10.1.0.0/30' -c 'end' -c 'write memory' >/dev/null 2>&1
./bin/vdc drift check 2>&1 | diffs_only > "$TMP/go.diffs"; go_rc=${PIPESTATUS[0]}
"$PY" "$ADAPTER" verify --device s2 --intended /srv/vdc/intended/s2.conf 2>&1 | diffs_only > "$TMP/py.diffs"; py_rc=${PIPESTATUS[0]}
if [ "$go_rc" -eq 2 ] && [ "$py_rc" -eq 2 ]; then ok "both exit 2 (drift)"; else bad "exit codes: go=$go_rc python=$py_rc"; fi
# A comparison of two empty lists would pass and prove nothing, so require content.
if [ ! -s "$TMP/go.diffs" ] || [ ! -s "$TMP/py.diffs" ]; then
  bad "at least one implementation reported no difference lines at all (the comparison would be vacuous)"
elif diff -u "$TMP/go.diffs" "$TMP/py.diffs" >/dev/null; then
  ok "identical difference lists ($(wc -l < "$TMP/go.diffs") line(s)):"; sed 's/^/        /' "$TMP/go.diffs"
else
  bad "the two implementations disagree about the drift:"; diff -u "$TMP/go.diffs" "$TMP/py.diffs" | sed 's/^/        /'
fi

head1 "4. the adapter's plan is the Go driver's plan (plumbing, not a second algorithm)"
./bin/vdc session --device s2 --intended /srv/vdc/intended/s2.conf > "$TMP/go.plan"
"$PY" "$ADAPTER" session --device s2 --intended /srv/vdc/intended/s2.conf > "$TMP/py.plan"
if diff -u "$TMP/go.plan" "$TMP/py.plan" >/dev/null; then
  ok "identical plans ($(wc -l < "$TMP/go.plan") commands; $(grep -cE '^no ip route|^no network' "$TMP/go.plan") of them are computed removals)"
  grep -nE '^no (ip route|network)' "$TMP/go.plan" | sed 's/^/        /'
else
  bad "the adapter sent a different plan"; diff -u "$TMP/go.plan" "$TMP/py.plan" | sed 's/^/        /'
fi

head1 "5. the Python write path converges a real device over SSH"
"$PY" "$ADAPTER" apply --device s2 --intended /srv/vdc/intended/s2.conf > "$TMP/apply.log" 2>&1; rc=$?
sed 's/^/        /' "$TMP/apply.log" | grep -E 'applied|drifted|unexpected|missing' | head -5
if [ "$rc" -eq 0 ]; then ok "the adapter applied the plan and re-read the device clean"; else bad "apply exited $rc"; fi
if ./bin/vdc drift check >/dev/null 2>&1; then ok "the Go implementation agrees the device is converged"; else bad "the Go implementation still sees drift"; fi
if docker exec clab-netlab-s2 vtysh -c 'show running-config' 2>/dev/null | grep -q '10.1.0.0/30'; then
  bad "the stray lines are still on the device"
else
  ok "the stray lines are gone from the device itself"
fi

head1 "6. both implementations see the same BGP sessions"
py_state=$("$PY" "$ADAPTER" sessions --device s1 | "$PY" -c 'import json,sys; d=json.load(sys.stdin); print(d["sessions"][0]["state"] if d["sessions"] else "none")')
go_state=$(./bin/vdc fabric status --inventory "$INV" 2>/dev/null | awk '/^s1 /{f=1} f&&/session/{print $NF; exit}')
if [ "$py_state" = "Established" ] && [ "$go_state" = "ok" ]; then
  ok "s1: python says $py_state, go says $go_state"
else
  bad "session state disagreement: python=$py_state go=$go_state"
fi

echo
printf 'python adapter: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ] || exit 1
