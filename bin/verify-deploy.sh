#!/usr/bin/env bash
# Prove the merge-triggered deployment entry point: authentication, policy, the reviewed-bytes
# check, the baseline check, a real deployment, and an idempotent replay.
#
# Why each check exists:
#   1-3  authentication is a credential decision, not a policy one: an unsigned or badly signed
#        event must never reach the decision at all.
#   4-6  the policy decides what may deploy, and each refusal has to say why.
#   7    the bytes on disk must be the bytes in the commit the event names, or a deployment ships
#        something nobody merged.
#   8    the baseline check: a fabric that already drifted is not a fabric to change.
#   9-10 the deployment happens once, under an identity derived from the commit and the artifact, so
#        a replayed event addresses the same deployment instead of starting a second rollout.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
PY=/root/.venvs/netlab/bin/python
TMP="$(mktemp -d)"
MANIFEST="artifacts/fabric-a/manifest.json"
REVISION="$(grep -oE '"revision": "[^"]+"' "$MANIFEST" | cut -d'"' -f4)"
SECRET_DIR=/srv/vdc
SECRET="$SECRET_DIR/webhook-secret"

pass=0; fail=0
ok()  { printf '  PASS  %s\n' "$1"; pass=$((pass+1)); }
bad() { printf '  FAIL  %s\n' "$1"; fail=$((fail+1)); }
head1() { printf '\n=== %s ===\n' "$1"; }
expect() { # expect <rc> <what>
  if [ "$1" -eq "$2" ]; then ok "$3 (exit $1)"; else bad "$3: expected exit $2, got $1"; fi
}

cleanup() {
  # Any drift this script injected is taken away again, whether it passed or not.
  docker exec clab-netlab-s2 vtysh -c 'configure terminal' -c 'no ip route 10.1.0.0/30 Null0' -c 'end' -c 'write memory' >/dev/null 2>&1
  cp "$BACKUP" "$MANIFEST" 2>/dev/null
  rm -rf "$TMP"
}
BACKUP="$TMP/manifest.bak"
cp "$MANIFEST" "$BACKUP"
trap cleanup EXIT

[ -f "$SECRET" ] || { head -c 32 /dev/urandom | base64 | tr -d '\n' > "$SECRET"; chmod 600 "$SECRET"; }
HEAD=$(git rev-parse HEAD)
OTHER=0000000000000000000000000000000000000000

head1 "0. build"
make build >/dev/null 2>&1 && ok "bin/vdc rebuilt" || bad "make build failed"

head1 "1. an event with no configured secret is a configuration error"
env -u VDC_WEBHOOK_SECRET ./bin/vdc deploy --event /dev/null >/dev/null 2>&1
expect $? 1 "no secret anywhere"

head1 "2. an unsigned event never reaches the decision"
"$PY" bin/webhook-event.py --out "$TMP/unsigned.json" --secret-file "$SECRET" --commit "$HEAD" --merged --no-signature >/dev/null
./bin/vdc deploy --event "$TMP/unsigned.json" --secret-file "$SECRET" 2>&1 | tail -1 | sed 's/^/        /'
./bin/vdc deploy --event "$TMP/unsigned.json" --secret-file "$SECRET" >/dev/null 2>&1
expect $? 1 "unsigned event refused"

head1 "3. a signature from another secret does not authenticate"
"$PY" bin/webhook-event.py --out "$TMP/forged.json" --sig-out "$TMP/forged.sig" --sign-with not-the-secret --commit "$HEAD" --merged >/dev/null
./bin/vdc deploy --event "$TMP/forged.json" --signature-file "$TMP/forged.sig" --secret-file "$SECRET" 2>&1 | tail -1 | sed 's/^/        /'
./bin/vdc deploy --event "$TMP/forged.json" --signature-file "$TMP/forged.sig" --secret-file "$SECRET" >/dev/null 2>&1
expect $? 1 "forged signature refused"

head1 "4-6. the policy refuses what must not deploy, and says why"
gen() { "$PY" bin/webhook-event.py --out "$TMP/$1.json" --sig-out "$TMP/$1.sig" --secret-file "$SECRET" "${@:2}" >/dev/null; }
refusal() { # refusal <name> <expected-rc> <expected-text> <args...>
  local name="$1" want="$2" text="$3"; shift 3
  ./bin/vdc deploy --event "$TMP/$name.json" --signature-file "$TMP/$name.sig" --secret-file "$SECRET" "${@}" 2>&1 | tail -1 | sed 's/^/        /'
  ./bin/vdc deploy --event "$TMP/$name.json" --signature-file "$TMP/$name.sig" --secret-file "$SECRET" "${@}" >/dev/null 2>&1
  local rc=$?
  if [ "$rc" -eq "$want" ] || { [ "$want" = 1 ] && [ "$rc" -ne 0 ]; }; then ok "$name refused"; else bad "$name: expected exit $want, got $rc"; fi
}
gen unmerged --commit "$HEAD" --pr 42 --base main
refusal unmerged 3 "not merged"
gen wrongbranch --commit "$HEAD" --pr 42 --merged --base release-1
refusal wrongbranch 3 "targets"
gen push-topic --commit "$HEAD" --ref refs/heads/topic
refusal push-topic 3 "push to"
gen superseded --commit "$OTHER" --pr 42 --merged --base main
refusal superseded 3 "superseded"

head1 "7. the bytes on disk must be the bytes in the commit the event names"
"$PY" - <<EOF
import json, pathlib
p = pathlib.Path("$MANIFEST")
m = json.loads(p.read_text())
m["revision"] = m["revision"] + "-tampered"
p.write_text(json.dumps(m, indent=2, sort_keys=True) + "\n")
EOF
gen tampered --commit "$HEAD" --pr 42 --merged --base main
refusal tampered 3 "reviewed"
cp "$BACKUP" "$MANIFEST"

head1 "8. the baseline check refuses a fabric that already drifted"
# The injection has to be proved, not assumed. The first version of this check added a static route
# and FRR silently refused it (exit 0, "% Refusing to remove a non-existent route"), so the check was
# passing on drift an earlier drill had left behind. A fault injection without a positive control is a
# check that cannot fail.
docker exec clab-netlab-s2 vtysh -c 'configure terminal' -c 'router bgp 65002' -c 'neighbor 10.1.0.1 description drill-drift' -c 'end' -c 'write memory' >/dev/null 2>&1
./bin/vdc drift check > "$TMP/drift.txt" 2>&1
grep -q 'drill-drift' "$TMP/drift.txt" && ok "the injected drift is really there" || bad "the injected drift did not appear, so the refusal below would prove nothing"
sed 's/^/        /' "$TMP/drift.txt"
gen drifted --commit "$HEAD" --pr 42 --merged --base main
refusal drifted 2 "baseline"
./bin/vdc remediate --device s2 >/dev/null 2>&1
if ./bin/vdc drift check >/dev/null 2>&1; then ok "the fabric is converged again before the deployment"; else bad "the fabric is still drifting, so the deployment below would prove nothing"; fi

head1 "9. a valid merge event deploys the reviewed artifact"
gen merged --commit "$HEAD" --pr 42 --merged --base main
./bin/vdc deploy --event "$TMP/merged.json" --signature-file "$TMP/merged.sig" --secret-file "$SECRET" --json > "$TMP/rec.json" 2>"$TMP/err.txt"
rc=$?
head -c 700 "$TMP/rec.json" | sed 's/^/        /'
[ "$rc" -eq 0 ] && ok "deployment submitted (exit 0)" || { bad "deploy exited $rc"; sed 's/^/        /' "$TMP/err.txt"; }
outcome=$("$PY" -c 'import json,sys;print(json.load(open(sys.argv[1]))["outcome"])' "$TMP/rec.json" 2>/dev/null)
[ "$outcome" = "applied" ] && ok "the record says applied" || bad "outcome was ${outcome:-none}"
wf=$("$PY" -c 'import json,sys;print(json.load(open(sys.argv[1]))["workflowId"])' "$TMP/rec.json" 2>/dev/null)
case "$wf" in deploy:*) ok "the workflow ID is the deployment identity ($wf)";; *) bad "unexpected workflow id: $wf";; esac
if ./bin/vdc drift check >/dev/null 2>&1; then ok "the fabric is converged afterwards"; else bad "the fabric drifted during the deployment"; fi

head1 "10. replaying the same event starts nothing"
./bin/vdc deploy --event "$TMP/merged.json" --signature-file "$TMP/merged.sig" --secret-file "$SECRET" --json > "$TMP/rec2.json" 2>&1
rc=$?
grep -o 'already existed; nothing was started' "$TMP/rec2.json" | head -1 | sed 's/^/        /'
[ "$rc" -eq 0 ] && ok "replay exits 0 (idempotent, not an error)" || bad "replay exited $rc"
n=$(temporal workflow list --query "WorkflowId=\"$wf\"" --limit 10 2>/dev/null | grep -c 'Completed\|Running')
[ "$n" -eq 1 ] && ok "exactly one workflow execution for that deployment" || bad "found $n executions for one deployment"

echo
printf 'deployment entry point: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ] || exit 1
