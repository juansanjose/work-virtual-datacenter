#!/usr/bin/env bash
# Acceptance for plan item 6: a latency target declared before the measurement, a measurement recorded on
# the object, a baseline compared with an improved policy, and a violation that stops rather than gets
# explained away.
#
#   tests/acceptance/inference-capacity/latency.sh
#
# With one GPU there is no second node to rebalance onto, and pretending otherwise would be exactly the
# "simulated placement presented as measured" failure the plan warns about. What is measured here is a real
# placement decision this platform can make: how much concurrency the single serving worker runs at. That
# is a policy, it has a latency cost, and it can be rejected by the objective.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
cd "$REPO"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
NS=inference
NAME=latency
OBJECTIVE=2000
PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); printf '  PASS  %s\n' "$*"; }
fail() { FAIL=$((FAIL + 1)); printf '  FAIL  %s\n' "$*"; }
say()  { printf '  %s\n' "$*"; }

phase() { kubectl -n "$NS" get icap "$1" -o jsonpath='{.status.capacity.phase}' 2>/dev/null; }
ready() { kubectl -n "$NS" get icap "$1" -o jsonpath='{.status.capacity.ready}' 2>/dev/null; }
cond()  { kubectl -n "$NS" get icap "$1" -o jsonpath="{.status.conditions[?(@.type==\"ServiceObjectiveMet\")].$2}" 2>/dev/null; }

cleanup() { ./bin/vdc inference delete "$NAME" >/dev/null 2>&1; }
trap cleanup EXIT

wait_ready() {
  local t="${2:-600}" i=0
  while [ $i -lt "$t" ]; do
    [ "$(phase "$1")" = "Ready" ] && [ "$(ready "$1")" = "1" ] && return 0
    sleep 5; i=$((i + 5))
  done
  return 1
}

printf '\n== 0. capacity with a declared objective ==\n'
systemctl restart vdc-inference.service >/dev/null 2>&1
sleep 5
cleanup; sleep 10
cat > /tmp/latency-icap.yaml <<YAML
apiVersion: inference.vdc.example.com/v1alpha1
kind: InferenceCapacity
metadata:
  name: $NAME
  namespace: $NS
spec:
  model: Qwen/Qwen2.5-0.5B-Instruct
  servedName: latency-model
  backend: vllm
  capacity:
    replicas: 1
  resources:
    gpu: 1
  serviceObjective:
    maxTimeToReadySeconds: 900
    p95LatencyMs: $OBJECTIVE
YAML
./bin/vdc inference submit -f /tmp/latency-icap.yaml 2>&1 | sed 's/^/  /'
if wait_ready "$NAME" 900; then
  pass "capacity is Ready, so there is something to measure"
else
  fail "capacity did not become Ready (phase $(phase "$NAME"))"; exit 1
fi
say "  declared objective: p95 <= ${OBJECTIVE}ms, workload: 16 tokens, one greedy completion per request"

printf '\n== 1. baseline measurement, and the improved policy compared against it ==\n'
./bin/vdc inference bench -name "$NAME" -requests 8 -concurrency 1 -compare 4 -max-tokens 16 2>&1 | sed 's/^/  /'
bench_rc=$?
say "  (bench exit $bench_rc: 0 means the recorded measurement met the objective)"

printf '\n== 2. the measurement is on the object, with its workload ==\n'
p95=$(kubectl -n "$NS" get icap "$NAME" -o jsonpath='{.status.service.measurement.p95Ms}' 2>/dev/null)
conc=$(kubectl -n "$NS" get icap "$NAME" -o jsonpath='{.status.service.measurement.concurrency}' 2>/dev/null)
reqs=$(kubectl -n "$NS" get icap "$NAME" -o jsonpath='{.status.service.measurement.requests}' 2>/dev/null)
within=$(kubectl -n "$NS" get icap "$NAME" -o jsonpath='{.status.service.measurement.withinObjective}' 2>/dev/null)
[ -n "$p95" ] && pass "status.service.measurement.p95Ms = ${p95}ms" || fail "no measurement recorded"
[ -n "$conc" ] && [ -n "$reqs" ] && pass "the measurement carries its workload: concurrency $conc, $reqs requests" \
  || fail "the measurement does not say what produced it"
[ "$within" = "true" ] && pass "the tool judged it within the objective" || fail "withinObjective = ${within}"

printf '\n== 3. the controller judged it, not the tool that measured it ==\n'
states=$(cond "$NAME" status); reasons=$(cond "$NAME" reason); msg=$(cond "$NAME" message)
if [ "$states" = "True" ]; then
  pass "ServiceObjectiveMet=True ($reasons)"
  say "  $msg"
else
  fail "ServiceObjectiveMet=${states:-<none>} ($reasons): $msg"
fi

printf '\n== 4. an objective the measurement cannot meet must stop the change, not be explained away ==\n'
kubectl -n "$NS" patch icap "$NAME" --type=merge -p '{"spec":{"serviceObjective":{"p95LatencyMs":1,"maxTimeToReadySeconds":900}}}' >/dev/null 2>&1
ok=0
for i in $(seq 1 40); do
  [ "$(cond "$NAME" status)" = "False" ] && [ "$(cond "$NAME" reason)" = "LatencyExceeded" ] && { ok=1; break; }
  sleep 5
done
if [ "$ok" = 1 ]; then
  pass "the violated objective is reported as LatencyExceeded"
  say "  $(cond "$NAME" message)"
else
  fail "the tightened objective was not reported (status $(cond "$NAME" status), reason $(cond "$NAME" reason))"
fi
# What "stop or revert" means here: the refusal is visible and the platform does not silently change
# capacity to chase a target it cannot reach.
sleep 10
rep=$(kubectl -n "$NS" get deployment "$NAME" -o jsonpath='{.spec.replicas}' 2>/dev/null)
[ "$rep" = "1" ] && pass "no capacity was silently added or removed to chase the objective (replicas still $rep)" \
  || fail "the controller changed capacity in response to a latency violation (replicas $rep)"
hist=$(kubectl -n "$NS" get icap "$NAME" -o jsonpath='{.status.history[*].reason}' 2>/dev/null)
printf '%s' "$hist" | grep -q "ServiceObjectiveMissed" && pass "the miss is in the object's lifecycle history" \
  || fail "the miss was not recorded in history: $hist"

printf '\n== 5. restoring a reachable objective restores the condition ==\n'
kubectl -n "$NS" patch icap "$NAME" --type=merge -p "{\"spec\":{\"serviceObjective\":{\"p95LatencyMs\":$OBJECTIVE,\"maxTimeToReadySeconds\":900}}}" >/dev/null 2>&1
ok=0
for i in $(seq 1 40); do
  [ "$(cond "$NAME" status)" = "True" ] && { ok=1; break; }
  sleep 5
done
[ "$ok" = 1 ] && pass "ServiceObjectiveMet is True again with the reachable objective" \
  || fail "the condition did not recover (status $(cond "$NAME" status), reason $(cond "$NAME" reason))"

printf '\nlatency objective acceptance: %d passed, %d failed\n' "$PASS" "$FAIL"
exit "$FAIL"