#!/usr/bin/env bash
# Acceptance for the second backend: the same InferenceCapacity contract, served by Ray Serve through KubeRay.
#
#   tests/acceptance/inference-capacity/ray.sh
#
# The claim under test is narrow and specific: a consumer submits the same object with `backend: ray` and
# gets serving capacity, without submitting a RayService, a RayCluster, a serve config or a Python file.
# Ray is slower to start than vLLM here (the image ships no model runtime, so the app installs torch and
# transformers on first start), and that cost is measured into the evidence rather than hidden.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
cd "$REPO"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
NS=inference
NAME=ray-capacity
PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); printf '  PASS  %s\n' "$*"; }
fail() { FAIL=$((FAIL + 1)); printf '  FAIL  %s\n' "$*"; }
say()  { printf '  %s\n' "$*"; }

phase() { kubectl -n "$NS" get icap "$1" -o jsonpath='{.status.capacity.phase}' 2>/dev/null; }

cleanup() {
  ./bin/vdc inference delete "$NAME" >/dev/null 2>&1
  sleep 5
  kubectl -n "$NS" delete rayservice "$NAME" --wait=false >/dev/null 2>&1
  kubectl -n "$NS" delete configmap "$NAME-serve-app" --wait=false >/dev/null 2>&1
}
trap cleanup EXIT

printf '\n== 0. the second adapter is present ==\n'
kubectl get crd rayservices.ray.io >/dev/null 2>&1 && pass "KubeRay's RayService CRD is installed" \
  || { fail "no RayService CRD: install KubeRay first"; exit 1; }
kubectl get deployment kuberay-operator -o jsonpath='{.status.readyReplicas}' | grep -q 1 \
  && pass "the KubeRay operator is ready" || fail "the KubeRay operator is not ready"

# The controller has to be running the build that has the ray adapter in it.
systemctl restart vdc-inference.service >/dev/null 2>&1
sleep 5
systemctl is-active vdc-inference.service | grep -qx active && pass "the controller restarted" \
  || fail "the controller is not running"

cleanup
sleep 5

printf '\n== 1. the same object, backend ray ==\n'
cat > /tmp/ray-icap.yaml <<YAML
apiVersion: inference.vdc.example.com/v1alpha1
kind: InferenceCapacity
metadata:
  name: $NAME
  namespace: $NS
spec:
  model: Qwen/Qwen2.5-0.5B-Instruct
  servedName: ray-model
  backend: ray
  capacity:
    replicas: 1
  resources:
    gpu: 1
    memory: 12Gi
  topology:
    nodeSelector:
      nvidia.com/gpu.product: Tesla-T4
  serviceObjective:
    maxTimeToReadySeconds: 1800
    p95LatencyMs: 20000
YAML
./bin/vdc inference submit -f /tmp/ray-icap.yaml 2>&1 | sed 's/^/  /'

say "  what the controller created, and what KubeRay did with it:"
for i in $(seq 1 60); do
  bk=$(kubectl -n "$NS" get icap "$NAME" -o jsonpath='{.status.backend}' 2>/dev/null)
  ph=$(phase "$NAME")
  [ -n "$bk" ] && break
  sleep 5
done
[ "$bk" = "ray" ] && pass "status.backend = ray (the adapter that ran is the one requested)" \
  || fail "status.backend = ${bk:-<none>}, want ray"

kubectl -n "$NS" get rayservice "$NAME" >/dev/null 2>&1 && pass "the controller created a RayService" \
  || fail "no RayService"
kubectl -n "$NS" get configmap "$NAME-serve-app" >/dev/null 2>&1 && pass "the controller created the serve app ConfigMap" \
  || fail "no serve-app ConfigMap"

printf '\n== 2. wait for capacity (the app installs its runtime on first start) ==\n'
start=$(date +%s)
ready=0
for i in $(seq 1 240); do
  [ "$(phase "$NAME")" = "Ready" ] && [ "$(kubectl -n "$NS" get icap "$NAME" -o jsonpath='{.status.capacity.ready}' 2>/dev/null)" = "1" ] && { ready=1; break; }
  sleep 5
done
elapsed=$(( $(date +%s) - start ))
if [ "$ready" = 1 ]; then
  pass "capacity reached Ready in ${elapsed}s"
  say "  $(kubectl -n "$NS" get icap "$NAME" -o jsonpath='{.status.conditions[?(@.type=="ModelServing")].message}')"
else
  fail "capacity did not reach Ready in ${elapsed}s (phase: $(phase "$NAME"))"
  say "  the pods KubeRay made:"
  kubectl -n "$NS" get pods --no-headers 2>/dev/null | sed 's/^/    /'
  say "  the RayService conditions:"
  kubectl -n "$NS" get rayservice "$NAME" -o jsonpath='{range .status.conditions[*]}  {.type}={.status} {.message}{"\n"}{end}' 2>/dev/null | sed 's/^/    /'
  say "  what the head pod said:"
  head=$(kubectl -n "$NS" get pods --no-headers 2>/dev/null | awk '/head/ {print $1}' | head -1)
  [ -n "$head" ] && kubectl -n "$NS" logs "$head" --tail=15 2>/dev/null | sed 's/^/    /'
fi

printf '\n== 3. inference through the Ray Serve endpoint ==\n'
if [ "$ready" = 1 ]; then
  kubectl -n "$NS" port-forward "svc/$NAME-serve-svc" 18001:8000 >/tmp/ray-pf.log 2>&1 &
  pf=$!
  up=0
  for i in $(seq 1 30); do curl -sf http://127.0.0.1:18001/health >/dev/null 2>&1 && { up=1; break; }; sleep 2; done
  if [ "$up" = 1 ]; then
    pass "the Ray Serve endpoint answers /health"
    models=$(curl -s http://127.0.0.1:18001/v1/models 2>/dev/null)
    printf '%s' "$models" | grep -q "ray-model" && pass "GET /v1/models lists ray-model" || fail "/v1/models: $models"
    answer=$(curl -s -X POST http://127.0.0.1:18001/v1/chat/completions -H 'Content-Type: application/json' \
      -d '{"model":"ray-model","messages":[{"role":"user","content":"Say pong"}],"max_tokens":16}' 2>/dev/null \
      | python3 -c 'import json,sys; print(json.load(sys.stdin)["choices"][0]["message"]["content"].strip())' 2>/dev/null)
    [ -n "$answer" ] && pass "a completion came back via Ray Serve: $answer" || fail "no completion from Ray Serve"
  else
    fail "the Ray Serve endpoint did not answer"
    sed 's/^/  /' /tmp/ray-pf.log | head -5
  fi
  kill $pf 2>/dev/null
fi

printf '\n== 4. the same contract, deleted the same way ==\n'
./bin/vdc inference delete "$NAME" >/dev/null 2>&1
gone=0
for i in $(seq 1 40); do
  kubectl -n "$NS" get icap "$NAME" >/dev/null 2>&1 || { gone=1; break; }
  sleep 5
done
[ "$gone" = 1 ] && pass "the object was removed" || fail "the object is stuck"
kubectl -n "$NS" get rayservice "$NAME" >/dev/null 2>&1 && fail "the RayService survived" || pass "the RayService was removed"
kubectl -n "$NS" get configmap "$NAME-serve-app" >/dev/null 2>&1 && fail "the ConfigMap survived" || pass "the serve ConfigMap was removed"

printf '\nray backend acceptance: %d passed, %d failed\n' "$PASS" "$FAIL"
exit "$FAIL"