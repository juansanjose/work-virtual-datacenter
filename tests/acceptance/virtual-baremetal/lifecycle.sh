#!/usr/bin/env bash
# Phase 5 acceptance for the host lifecycle (plan item 5).
#
#   tests/acceptance/virtual-baremetal/lifecycle.sh
#
# The plan asks for a lifecycle with persistent state, versioned transitions and health checks, and its
# acceptance is specific: failed health validation prevents readiness, and drain and repair return a healthy
# guest to service. Both are driven here against the real guest, with a real failure (the guest is stopped
# underneath the lifecycle, not mocked).
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
cd "$REPO"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
export VDC_HOST_STORE=/srv/vdc/virtual-baremetal/hosts-acceptance.json
NS=virtual-baremetal
GUEST=bm-01
PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); printf '  PASS  %s\n' "$*"; }
fail() { FAIL=$((FAIL + 1)); printf '  FAIL  %s\n' "$*"; }
say()  { printf '  %s\n' "$*"; }

state()  { ./bin/vdc host get "$GUEST" 2>/dev/null | sed -n 's/^.*state \([a-z]*\).*version \([0-9]*\).*/\1 \2/p'; }
just_state() { state | awk '{print $1}'; }
version()    { state | awk '{print $2}'; }
vmi_phase()  { kubectl -n "$NS" get vmi "$GUEST" -o jsonpath='{.status.phase}' 2>/dev/null; }
# "absent or not Running" is what matters: a VMI in Succeeded/Failed is a pod on its way out, not a guest
# still serving, and counting it as running fails a healthy shutdown.
vmi_running() { [ "$(vmi_phase)" = "Running" ] && echo yes || echo no; }

stop_guest() {
  kubectl -n "$NS" patch vm "$GUEST" --type=merge -p '{"spec":{"runStrategy":"Halted"}}' >/dev/null 2>&1
  for _ in $(seq 1 20); do [ -z "$(vmi_phase)" ] && break; sleep 2; done
}

trap 'kubectl -n "$NS" patch vm "$GUEST" --type=merge -p "{\"spec\":{\"runStrategy\":\"Manual\"}}" >/dev/null 2>&1' EXIT

printf '\n== 0. a clean host record ==\n'
rm -f "$VDC_HOST_STORE"
stop_guest
./bin/vdc host add "$GUEST" -notes "the KubeVirt guest this phase created" 2>&1 | sed 's/^/  /'
[ "$(just_state)" = "discovered" ] && pass "a new host starts in discovered" || fail "state is $(just_state)"

printf '\n== 1. provisioning and validation ==\n'
./bin/vdc host transition "$GUEST" provisioning -reason "requested for the lab" 2>&1 | sed 's/^/  /'
[ "$(just_state)" = "provisioning" ] && pass "discovered -> provisioning" || fail "state is $(just_state)"
./bin/vdc host transition "$GUEST" validating -reason "power on and boot" 2>&1 | sed 's/^/  /'
[ "$(just_state)" = "validating" ] && pass "provisioning -> validating" || fail "state is $(just_state)"
[ "$(vmi_phase)" = "Running" ] && pass "validation powered the guest on: VMI Running" \
  || fail "no Running VMI after validation (phase $(vmi_phase))"
v=$(version)
./bin/vdc host transition "$GUEST" ready -reason "health passed" 2>&1 | sed 's/^/  /'
[ "$(just_state)" = "ready" ] && pass "validating -> ready" || fail "state is $(just_state)"
[ "$(version)" -gt "$v" ] && pass "the transition raised the version ($v -> $(version))" \
  || fail "version did not move: $v -> $(version)"

printf '\n== 2. a stale version is refused rather than overwriting a decision ==\n'
out=$(./bin/vdc host transition "$GUEST" draining -reason "should be refused" -expect-version 1 2>&1); rc=$?
[ "$rc" -ne 0 ] && printf '%s' "$out" | grep -qi "moved on" && pass "a stale -expect-version is refused: $(printf '%s' "$out" | head -1)" \
  || fail "stale version was not refused (exit $rc: $out)"
[ "$(just_state)" = "ready" ] && pass "the refused transition changed nothing" || fail "state moved to $(just_state)"

printf '\n== 3. failed health validation prevents readiness ==\n'
./bin/vdc host transition "$GUEST" draining -reason "maintenance window" 2>&1 | sed 's/^/  /'
[ "$(just_state)" = "draining" ] && pass "ready -> draining" || fail "state is $(just_state)"
[ "$(vmi_running)" = "yes" ] && pass "draining did not kill the guest: in-flight work can finish" || fail "the guest stopped while draining"
say "  stopping the guest underneath the lifecycle, which is the failure this check is about:"
stop_guest
out=$(./bin/vdc host transition "$GUEST" ready -reason "return to service" 2>&1); rc=$?
printf '%s\n' "$out" | sed 's/^/  /'
[ "$(just_state)" = "quarantined" ] && pass "the host went to quarantine instead of ready" || fail "state is $(just_state), want quarantined"
[ "$rc" -eq 3 ] && pass "the CLI exits 3 for a health refusal, so a script can branch on it" || fail "exit was $rc, want 3"
./bin/vdc host get "$GUEST" 2>/dev/null | grep -q "health validation failed" && pass "the reason is recorded in the history" \
  || fail "no health reason in the history"

printf '\n== 4. repair returns a healthy guest to service ==\n'
./bin/vdc host transition "$GUEST" repairing -reason "reset the guest" 2>&1 | sed 's/^/  /'
[ "$(just_state)" = "repairing" ] && pass "quarantined -> repairing" || fail "state is $(just_state)"
./bin/vdc host transition "$GUEST" validating -reason "power back on" 2>&1 | sed 's/^/  /'
[ "$(vmi_phase)" = "Running" ] && pass "repair powered the guest back on" || fail "guest is not running (phase $(vmi_phase))"
./bin/vdc host transition "$GUEST" ready -reason "validated after repair" 2>&1 | sed 's/^/  /'
[ "$(just_state)" = "ready" ] && pass "the host returned to service as ready" || fail "state is $(just_state)"

printf '\n== 5. identity and state survive a restart of the tooling ==\n'
before=$(md5sum "$VDC_HOST_STORE" | cut -d' ' -f1)
./bin/vdc host list | sed 's/^/  /'
after=$(md5sum "$VDC_HOST_STORE" | cut -d' ' -f1)
[ "$before" = "$after" ] && pass "reading the state does not rewrite it" || fail "a read modified the state file"
[ -s "$VDC_HOST_STORE" ] && pass "state lives outside the process ($VDC_HOST_STORE)" || fail "no state file"
./bin/vdc host get "$GUEST" | grep -q "v$(version)" && pass "the history is readable by a new process, with versions" \
  || fail "the history is not in the state file"

printf '\n== 6. decommission ==\n'
./bin/vdc host transition "$GUEST" decommissioned -reason "end of the exercise" 2>&1 | sed 's/^/  /'
[ "$(just_state)" = "decommissioned" ] && pass "ready -> decommissioned" || fail "state is $(just_state)"
[ "$(vmi_running)" = "no" ] && pass "decommissioning powered the guest off (no Running VMI)" || fail "the guest is still Running"
out=$(./bin/vdc host transition "$GUEST" ready -reason "resurrect" 2>&1); rc=$?
[ "$rc" -ne 0 ] && pass "decommissioned is terminal: $(printf '%s' "$out" | head -1)" || fail "a decommissioned host was resurrected"

printf '\nhost lifecycle acceptance: %d passed, %d failed\n' "$PASS" "$FAIL"
exit "$FAIL"