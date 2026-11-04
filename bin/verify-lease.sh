#!/usr/bin/env bash
# Prove the fabric lease: one writer per device, taken by a rollout, visible to an operator, and
# recoverable when a rollout dies.
#
# Why each check exists:
#   1    a lease an operator takes must be visible to the rollouts, or it is not a lease;
#   2-4  a rollout that finds the fabric leased must refuse WITHOUT reading or writing a device --
#        proved by hashing both devices' running configurations before and after, not by the message;
#   5    a rollout must not steal an unexpired lease, and a foreign release must be refused;
#   6-7  after the owner releases, the fabric works again, and a successful rollout leaks no lease;
#   8    two *different* deployments of the same fabric -- different workflow IDs, so invisible to each
#        other by identity alone -- cannot both hold it;
#   9    an expired lease is taken over and the takeover records who had it;
#   10   a change the device rejects fails at the canary, rolls back, and says so.
#
# Every change is generated fresh with a unique ID, and that matters. A change ID that already has a
# completed execution is a REPLAY: reusing one tests nothing about the lease, because it returns the
# earlier outcome without starting a workflow -- and so without ever trying to take the fabric. The
# first version of this script reused changes/add-prefix.yaml and reported exactly that confusion.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
TMP="$(mktemp -d)"
RUN="$(date +%s)"
pass=0; fail=0
ok()   { printf '  PASS  %s\n' "$1"; pass=$((pass+1)); }
bad()  { printf '  FAIL  %s\n' "$1"; fail=$((fail+1)); }
step() { printf '\n=== %s ===\n' "$1"; }

# A device's running configuration, hashed: the only honest way to say "nothing was touched".
fingerprint() { docker exec "clab-netlab-$1" vtysh -c 'show running-config' 2>/dev/null | sha256sum | cut -c1-16; }

# A change that is idempotent on purpose: setting the same neighbour description twice is not an
# error and leaves the session up, so it can be applied to a fabric in any state.
describe_change() { # describe_change <suffix> <description text>
  cat > "$TMP/$1.yaml" <<YAML
id: fabric-a/lease-drill-$RUN-$1
description: >-
  Lease drill $RUN/$1: give the link neighbour a description. Idempotent on purpose, so the change
  applies to a fabric in any state, and the session assertions prove peering was not disturbed.
steps:
  - device: s1
    commands:
      - configure terminal
      - router bgp 65001
      - neighbor 10.1.0.2 description "$2"
      - end
      - write memory
assertions:
  - device: s1
    kind: bgp-established
    peer: 10.1.0.2
  - device: s2
    kind: bgp-established
    peer: 10.1.0.1
rollbackAssertions:
  - device: s1
    kind: bgp-established
    peer: 10.1.0.2
  - device: s2
    kind: bgp-established
    peer: 10.1.0.1
YAML
}

cleanup() {
  for owner in "maintenance:drill" "crashy-rollout" "deploy:drill-a"; do
    ./bin/vdc lock release --device s1 --owner "$owner" >/dev/null 2>&1
    ./bin/vdc lock release --device s2 --owner "$owner" >/dev/null 2>&1
  done
  # This drill changes a device on purpose, so it converges it again on the way out -- including when
  # it fails. A drill that leaves drift behind makes the NEXT drill's baseline check refuse, which
  # looks like a fault in whatever ran second.
  timeout 180 ./bin/vdc remediate --device s1 >/dev/null 2>&1
  rm -rf "$TMP"
}
trap cleanup EXIT

step "0. build, worker, and this run's changes"
make build >/dev/null 2>&1 && make deploy-worker >/dev/null 2>&1 && ok "bin/vdc built, worker restarted" || bad "build or worker restart failed"
for n in a b c d; do describe_change "$n" "lease drill $RUN $n"; done
ok "generated fresh changes (run $RUN)"
./bin/vdc lock list | sed 's/^/        /'

step "1. an operator takes the fabric"
./bin/vdc lock take --device s1 --device s2 --owner "maintenance:drill" --ttl 5m | sed 's/^/        /'
./bin/vdc lock list | sed 's/^/        /'
./bin/vdc lock list | grep -q "maintenance:drill" && ok "the lease is visible" || bad "the lease is not visible"

step "2-4. a deployment refuses, and does not touch a device"
before_s1=$(fingerprint s1); before_s2=$(fingerprint s2)
printf '        s1 before %s, s2 before %s\n' "$before_s1" "$before_s2"
./bin/vdc submit --change "$TMP/a.yaml" --timeout 4m > "$TMP/refused.txt" 2>&1
rc=$?
grep -o 'leased by maintenance:drill[^)]*)' "$TMP/refused.txt" | head -1 | sed 's/^/        /'
[ "$rc" -ne 0 ] && ok "the deployment refused (exit $rc)" || bad "the deployment ran while the fabric was leased"
grep -q 'leased by maintenance:drill' "$TMP/refused.txt" && ok "the refusal names the holder" || bad "the refusal does not name the holder"
[ "$(fingerprint s1)" = "$before_s1" ] && ok "s1's running configuration is byte-identical" || bad "s1 was modified while leased"
[ "$(fingerprint s2)" = "$before_s2" ] && ok "s2's running configuration is byte-identical" || bad "s2 was modified while leased"

step "5. it did not steal the lease, and a foreign release is refused"
./bin/vdc lock list | grep -q "maintenance:drill" && ok "the operator still holds it" || bad "the rollout took someone else's lease"
./bin/vdc lock release --device s1 --owner "deploy:someone-else" >/dev/null 2>&1
[ $? -ne 0 ] && ok "a release by another owner is refused" || bad "a release by another owner was accepted"

step "6-7. after the release the fabric works, and a rollout leaks no lease"
./bin/vdc lock release --device s1 --device s2 --owner "maintenance:drill" | sed 's/^/        /'
./bin/vdc submit --change "$TMP/b.yaml" --timeout 4m > "$TMP/ran.txt" 2>&1
rc=$?
tail -3 "$TMP/ran.txt" | sed 's/^/        /'
[ "$rc" -eq 0 ] && ok "the deployment ran (exit 0)" || bad "the deployment failed after the release (exit $rc)"
if ./bin/vdc lock list | grep -qE 'held|EXPIRED'; then bad "a successful rollout leaked a lease"; else ok "no lease left behind after a successful rollout"; fi

step "8. two different deployments cannot both hold the fabric"
refusals=0
for attempt in 1 2; do
  ./bin/vdc submit --change "$TMP/c.yaml" --timeout 4m > "$TMP/race-c.txt" 2>&1 &
  pid_c=$!
  ./bin/vdc submit --change "$TMP/d.yaml" --timeout 4m > "$TMP/race-d.txt" 2>&1 &
  pid_d=$!
  wait $pid_c; rc_c=$?
  wait $pid_d; rc_d=$?
  refusals=$(cat "$TMP/race-c.txt" "$TMP/race-d.txt" | grep -c 'leased by')
  printf '        attempt %s: c exit=%s d exit=%s, refusals on a held lease: %s\n' "$attempt" "$rc_c" "$rc_d" "$refusals"
  [ "$refusals" -ge 1 ] && break
  # No refusal means the two never overlapped. Regenerate and try once more rather than report a pass
  # for a race that did not happen.
  describe_change "c$attempt" "lease drill $RUN c$attempt"
  describe_change "d$attempt" "lease drill $RUN d$attempt"
done
[ "$refusals" -ge 1 ] && ok "the second deployment refused on the lease" || bad "both deployments held the fabric at once"
grep -h -o 'leased by deploy[^)]*)' "$TMP/race-c.txt" "$TMP/race-d.txt" | head -1 | sed 's/^/        /'

step "9. an expired lease is taken over, and the takeover is recorded"
./bin/vdc lock take --device s1 --owner "crashy-rollout" --ttl 2s >/dev/null
./bin/vdc lock list | sed 's/^/        /'
sleep 3
./bin/vdc lock take --device s1 --owner "deploy:drill-a" --ttl 1m | sed 's/^/        /'
./bin/vdc lock list | grep 'deploy:drill-a' | sed 's/^/        /'
./bin/vdc lock list | grep -q 'taken over from crashy-rollout' && ok "the takeover names the previous owner" || bad "the takeover does not say who had it"
./bin/vdc lock release --device s1 --owner "deploy:drill-a" >/dev/null

step "10. a change the device rejects fails at the canary and rolls back"
cat > "$TMP/rejected.yaml" <<YAML
id: fabric-a/lease-drill-$RUN-rejected
description: A change the device must reject, to prove the failure is loud and the rollback holds.
steps:
  - device: s1
    commands:
      - configure terminal
      - no ip route 10.55.55.0/24 blackhole
      - end
assertions:
  - device: s1
    kind: bgp-established
    peer: 10.1.0.2
rollbackAssertions:
  - device: s1
    kind: bgp-established
    peer: 10.1.0.2
  - device: s2
    kind: bgp-established
    peer: 10.1.0.1
YAML
before_reject=$(fingerprint s1)
./bin/vdc submit --change "$TMP/rejected.yaml" --timeout 4m > "$TMP/rejected.txt" 2>&1
rc=$?
grep -oE "the device rejected a command.*" "$TMP/rejected.txt" | head -1 | sed 's/^/        /'
[ "$rc" -ne 0 ] && ok "the rejected change failed (exit $rc)" || bad "a change the device rejects reported success"
grep -q "rejected a command" "$TMP/rejected.txt" && ok "the device's own refusal is in the report" || bad "the device's refusal is not reported"
# The claim is not "it fails" but "it fails once": a refusal is deterministic, so a retry only delays
# the failure and multiplies the evidence. This check exists because the first implementation claimed
# that in a unit test only -- the sentinel did not survive the activity boundary, so the live path
# attempted the refused command three times.
if grep -q "apply attempt 2" "$TMP/rejected.txt"; then bad "the refusal was retried: a deterministic refusal must be attempted once"; else ok "the refusal was attempted exactly once"; fi
[ "$(fingerprint s1)" = "$before_reject" ] && ok "s1 was rolled back to its baseline" || bad "s1 was left modified by a failed change"
if ./bin/vdc lock list | grep -qE 'held|EXPIRED'; then bad "a failed rollout leaked a lease"; else ok "the failed rollout released the lease"; fi

step "11. the drill leaves the fabric converged"
./bin/vdc remediate --device s1 >/dev/null 2>&1
if ./bin/vdc drift check >/dev/null 2>&1; then ok "no drift: the next drill starts from the intended state"; else bad "drift left behind: $(./bin/vdc drift check 2>&1 | head -3)"; fi

echo
printf 'fabric lease: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ] || exit 1
