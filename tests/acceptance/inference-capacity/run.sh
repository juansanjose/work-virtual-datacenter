#!/usr/bin/env bash
# Acceptance for use case 2: the declarative contract, driven end to end on the one T4.
#
#   tests/acceptance/inference-capacity/run.sh
#
# What it asserts, in order, because each is a distinct claim the plan makes:
#
#   1. a submitted InferenceCapacity is reconciled into a backend that serves
#   2. inference through the Service the controller created returns tokens
#   3. scaling to zero withdraws the capacity and frees the GPU, and says so
#   4. scaling back up restores serving capacity
#   5. asking for more capacity than exists is refused as a condition, not a Pending deployment
#   6. restarting the controller duplicates nothing and keeps the object reconciled
#   7. deleting the request compensates: backend gone, then the object
#
# The controller runs from the host against the cluster, because this lab has no image registry: the
# binary supports in-cluster credentials (rest.InClusterConfig) but there is nowhere to push an image to.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
cd "$REPO"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
NS=inference
NAME=acceptance
LOG=/srv/vdc/inference-capacity-controller.log
PASS=0
FAIL=0

pass() { PASS=$((PASS + 1)); printf '  PASS  %s\n' "$*"; }
fail() { FAIL=$((FAIL + 1)); printf '  FAIL  %s\n' "$*"; }
say()  { printf '  %s\n' "$*"; }

phase() { kubectl -n "$NS" get icap "$1" -o jsonpath='{.status.capacity.phase}' 2>/dev/null; }
ready() { kubectl -n "$NS" get icap "$1" -o jsonpath='{.status.capacity.ready}' 2>/dev/null; }
gen()   { kubectl -n "$NS" get icap "$1" -o jsonpath='{.metadata.generation}' 2>/dev/null; }
obs()   { kubectl -n "$NS" get icap "$1" -o jsonpath='{.status.observedGeneration}' 2>/dev/null; }
cond()  { kubectl -n "$NS" get icap "$1" -o jsonpath="{.status.conditions[?(@.type==\"$2\")].reason}" 2>/dev/null; }

wait_phase() { # name phase timeout_s
  local n="$1" want="$2" t="${3:-300}" i=0
  while [ $i -lt "$t" ]; do
    [ "$(phase "$n")" = "$want" ] && return 0
    sleep 5; i=$((i + 5))
  done
  return 1
}

# Waiting for the *phase* is not enough for "serving capacity came back": phase Ready with 0 of 0 workers
# is also Ready (capacity deliberately withdrawn), so a check that only reads the phase is satisfied
# instantly by the state it is supposed to have recovered from. This waits for actual ready capacity.
wait_ready() { # name count timeout_s
  local n="$1" want="$2" t="${3:-600}" i=0
  while [ $i -lt "$t" ]; do
    [ "$(phase "$n")" = "Ready" ] && [ "$(ready "$n")" = "$want" ] && return 0
    sleep 5; i=$((i + 5))
  done
  return 1
}

controller_up() {
  pgrep -f "[v]dc inference controller" >/dev/null
}

start_controller() {
  controller_up && return 0
  nohup ./bin/vdc inference controller -namespace "$NS" -interval 5s >"$LOG" 2>&1 &
  for _ in $(seq 1 30); do controller_up && return 0; sleep 1; done
  return 1
}

stop_controller() {
  for pid in $(pgrep -f "[v]dc inference controller"); do kill "$pid" 2>/dev/null; done
  sleep 2
}

cleanup() {
  # Leave nothing behind except the log: a drill that fails mid-way must not poison the next run.
  kubectl -n "$NS" delete icap "$NAME" --wait=false >/dev/null 2>&1
  sleep 3
  kubectl -n "$NS" delete deployment "$NAME" --wait=false >/dev/null 2>&1
  kubectl -n "$NS" delete service "$NAME" --wait=false >/dev/null 2>&1
}
trap cleanup EXIT

printf '\n== 0. preconditions ==\n'
kubectl apply -f api/crd.yaml 2>&1 | sed 's/^/  /'
kubectl get crd inferencecapacities.inference.vdc.example.com >/dev/null 2>&1 \
  && pass "the CRD is installed" || { fail "the CRD is not installed"; exit 1; }
kubectl get node k8s-w1 -o jsonpath='{.status.allocatable.nvidia\.com/gpu}' | grep -q 1 \
  && pass "k8s-w1 advertises one GPU" || fail "no GPU on the cluster"

# The script-deployed backend from the earlier step would hold the only GPU, and the controller would then
# correctly report insufficient capacity for a request it should be able to satisfy.
if kubectl -n "$NS" get deployment vllm-qwen-small >/dev/null 2>&1; then
  say "removing the script-deployed backend so the controller owns the GPU"
  kubectl -n "$NS" delete deployment vllm-qwen-small --wait=true --timeout=120s >/dev/null 2>&1
  kubectl -n "$NS" delete service vllm-qwen-small >/dev/null 2>&1
  sleep 5
fi

start_controller && pass "the controller is running" || { fail "the controller did not start"; exit 1; }

cleanup
sleep 3

printf '\n== 1. a submitted request becomes serving capacity ==\n'
cat > /tmp/acceptance-icap.yaml <<YAML
apiVersion: inference.vdc.example.com/v1alpha1
kind: InferenceCapacity
metadata:
  name: $NAME
  namespace: $NS
spec:
  model: Qwen/Qwen2.5-0.5B-Instruct
  servedName: acceptance-model
  backend: vllm
  capacity:
    replicas: 1
  resources:
    gpu: 1
    memory: 12Gi
  topology:
    nodeSelector:
      nvidia.com/gpu.product: Tesla-T4
  serviceObjective:
    maxTimeToReadySeconds: 600
    p95LatencyMs: 2000
YAML
./bin/vdc inference submit -f /tmp/acceptance-icap.yaml 2>&1 | sed 's/^/  /'
if wait_ready "$NAME" 1 600; then
  pass "the request reached Ready"
  say "  time to ready: $(kubectl -n "$NS" get icap "$NAME" -o jsonpath='{.status.service.timeToReadySeconds}')s"
  say "  endpoint:      $(kubectl -n "$NS" get icap "$NAME" -o jsonpath='{.status.service.endpoint}')"
  [ "$(ready "$NAME")" = "1" ] && pass "one worker is ready" || fail "ready = $(ready "$NAME"), want 1"
  g=$(gen "$NAME"); o=$(obs "$NAME")
  [ "$g" = "$o" ] && pass "observedGeneration ($o) caught up with generation ($g)" \
                  || fail "generation $g but observedGeneration $o"
  [ "$(cond "$NAME" Ready)" = "Ready" ] && pass "the Ready condition carries reason Ready" || fail "Ready condition reason: $(cond "$NAME" Ready)"
else
  fail "the request did not reach Ready (phase: $(phase "$NAME"))"
  kubectl -n "$NS" get icap "$NAME" -o yaml 2>/dev/null | tail -30 | sed 's/^/  /'
fi

printf '\n== 2. inference through the Service the controller created ==\n'
svc=$(kubectl -n "$NS" get svc "$NAME" -o jsonpath='{.metadata.name}' 2>/dev/null)
if [ -n "$svc" ]; then
  kubectl -n "$NS" port-forward "svc/$NAME" 18000:8000 >/tmp/pf.log 2>&1 &
  pf=$!
  for _ in $(seq 1 20); do curl -sf http://127.0.0.1:18000/health >/dev/null 2>&1 && break; sleep 1; done
  answer=$(curl -s -X POST http://127.0.0.1:18000/v1/chat/completions \
    -H 'Content-Type: application/json' \
    -d '{"model":"acceptance-model","messages":[{"role":"user","content":"Reply with exactly one word: pong"}],"max_tokens":20,"temperature":0}' \
    2>/dev/null | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["choices"][0]["message"]["content"].strip())' 2>/dev/null)
  kill $pf 2>/dev/null
  if [ -n "$answer" ]; then pass "a completion came through the Service: $answer"
  else fail "no completion came through the Service"; fi
else
  fail "the controller did not create a Service"
fi

printf '\n== 3. scaling to zero withdraws capacity and frees the GPU ==\n'
kubectl -n "$NS" patch icap "$NAME" --type=merge -p '{"spec":{"capacity":{"replicas":0}}}' >/dev/null 2>&1
ok=0
for _ in $(seq 1 40); do
  [ "$(kubectl -n "$NS" get deployment "$NAME" -o jsonpath='{.spec.replicas}' 2>/dev/null)" = "0" ] && { ok=1; break; }
  sleep 5
done
[ "$ok" = 1 ] && pass "the deployment was scaled to zero" || fail "the deployment was not scaled to zero"
[ "$(ready "$NAME")" = "0" ] && pass "status reports zero ready workers" || fail "ready = $(ready "$NAME") after scaling down"
sleep 20
gpupods=$(kubectl get pods -A -o json 2>/dev/null | python3 -c '
import json,sys
n=0
for p in json.load(sys.stdin)["items"]:
    if p["metadata"].get("namespace")!="inference": continue
    for c in p["spec"]["containers"]:
        if (c.get("resources",{}).get("limits") or {}).get("nvidia.com/gpu"): n+=1
print(n)')
[ "$gpupods" = "0" ] && pass "no pod in the namespace holds a GPU any more" || fail "$gpupods pod(s) still hold a GPU"

printf '\n== 4. scaling back up restores serving capacity ==\n'
kubectl -n "$NS" patch icap "$NAME" --type=merge -p '{"spec":{"capacity":{"replicas":1}}}' >/dev/null 2>&1
if wait_ready "$NAME" 1 600; then
  pass "capacity came back to Ready with one worker"
else
  fail "capacity did not come back (phase $(phase "$NAME"), ready $(ready "$NAME"))"
fi

printf '\n== 5. asking for more than exists is refused, not left Pending ==\n'
kubectl -n "$NS" patch icap "$NAME" --type=merge -p '{"spec":{"capacity":{"replicas":2}}}' >/dev/null 2>&1
if wait_phase "$NAME" InsufficientCapacity 180; then
  pass "the request reports InsufficientCapacity"
  say "  $(kubectl -n "$NS" get icap "$NAME" -o jsonpath='{.status.conditions[?(@.type=="CapacityAdmitted")].message}')"
  [ "$(kubectl -n "$NS" get deployment "$NAME" -o jsonpath='{.spec.replicas}')" != "2" ] \
    && pass "no deployment of two workers was created" || fail "a two-worker deployment exists despite one GPU"
else
  fail "phase = $(phase "$NAME"), want InsufficientCapacity"
fi
kubectl -n "$NS" patch icap "$NAME" --type=merge -p '{"spec":{"capacity":{"replicas":1}}}' >/dev/null 2>&1
wait_ready "$NAME" 1 600 && pass "back to Ready once the request fits again" || fail "did not return to Ready"

printf '\n== 6. restarting the controller duplicates nothing ==\n'
deploys_before=$(kubectl -n "$NS" get deployment --no-headers 2>/dev/null | wc -l)
svcs_before=$(kubectl -n "$NS" get service --no-headers 2>/dev/null | wc -l)
stop_controller
say "  controller stopped"
start_controller && pass "the controller restarted" || fail "the controller did not restart"
sleep 15
deploys_after=$(kubectl -n "$NS" get deployment --no-headers 2>/dev/null | wc -l)
svcs_after=$(kubectl -n "$NS" get service --no-headers 2>/dev/null | wc -l)
[ "$deploys_before" = "$deploys_after" ] && pass "deployments: $deploys_before before, $deploys_after after" \
  || fail "deployments changed across a restart: $deploys_before -> $deploys_after"
[ "$svcs_before" = "$svcs_after" ] && pass "services: $svcs_before before, $svcs_after after" \
  || fail "services changed across a restart: $svcs_before -> $svcs_after"
[ "$(phase "$NAME")" = "Ready" ] && pass "the object is still reconciled after the restart" \
  || fail "phase after restart: $(phase "$NAME")"

printf '\n== 7. deletion compensates, then releases the object ==\n'
./bin/vdc inference delete "$NAME" 2>&1 | sed 's/^/  /'
gone=0
for _ in $(seq 1 40); do
  if ! kubectl -n "$NS" get icap "$NAME" >/dev/null 2>&1; then gone=1; break; fi
  sleep 5
done
[ "$gone" = 1 ] && pass "the object was removed (so the finalizer was released)" || fail "the object still exists: finalizer stuck"
kubectl -n "$NS" get deployment "$NAME" >/dev/null 2>&1 && fail "the deployment survived" || pass "the deployment was removed"
kubectl -n "$NS" get service "$NAME" >/dev/null 2>&1 && fail "the service survived" || pass "the service was removed"

printf '\ninference capacity acceptance: %d passed, %d failed\n' "$PASS" "$FAIL"
exit "$FAIL"