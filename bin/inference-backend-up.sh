#!/usr/bin/env bash
# Bring up the vLLM backend on the T4 and prove it serves, including after the worker is killed.
#
#   bin/inference-backend-up.sh [--no-recovery]
#
# What it proves, in order, because each step is worthless if the one before it is assumed:
#
#   1. the pod is admitted with nvidia.com/gpu, so the resource is real and the scheduler agrees
#   2. the readiness probe passes, which means the weights are loaded and the engine is serving
#   3. GET /v1/models lists the model under the name the declarative contract will use
#   4. POST /v1/chat/completions returns tokens, so this is inference and not a health endpoint
#   5. deleting the worker brings back a serving pod, and it serves again
#
# Step 5 is why this script exists in this shape: "declarative capacity and recovery" is a claim about
# what happens when a worker dies, so the death has to be caused.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
NS=inference
APP=vllm-qwen-small
MANIFEST=use-cases/together-inference-capacity/backends/vllm/deployment.yaml
RECOVERY=1
[ "${1:-}" = "--no-recovery" ] && RECOVERY=""

PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); printf '  PASS  %s\n' "$*"; }
fail() { FAIL=$((FAIL + 1)); printf '  FAIL  %s\n' "$*"; }
say()  { printf '  %s\n' "$*"; }

# Ask the server a question from inside the pod. The vLLM image carries python, not necessarily curl,
# and going through the loopback address proves the pod serves rather than the Service routing it.
#
# The program goes in with -c and the prompt in argv, deliberately: `kubectl exec` does not attach
# stdin without -i, so `python3 - <<PROGRAM` reads nothing and prints nothing, which looks exactly
# like a model that returned no tokens. That cost one run here, twice, because the failure was hidden
# behind 2>/dev/null. Errors are now printed as JSON and shown by the caller.
ask() {
  local pod="$1" prompt="$2"
  kubectl -n "$NS" exec "$pod" -c vllm -- python3 -c '
import json, sys, urllib.request
prompt = sys.argv[1]
req = urllib.request.Request(
    "http://127.0.0.1:8000/v1/chat/completions",
    data=json.dumps({"model": "qwen-small",
                     "messages": [{"role": "user", "content": prompt}],
                     "max_tokens": 40, "temperature": 0}).encode(),
    headers={"Content-Type": "application/json"})
try:
    d = json.load(urllib.request.urlopen(req, timeout=180))
    print(json.dumps({"text": d["choices"][0]["message"]["content"].strip(),
                      "tokens": d.get("usage", {}).get("completion_tokens"),
                      "model": d.get("model")}))
except Exception as exc:
    print(json.dumps({"error": f"{type(exc).__name__}: {exc}"}))
' "$prompt"
}

say "1. deploy $APP (image pinned by digest, nvidia.com/gpu: 1)"
kubectl apply -f "$MANIFEST" 2>&1 | sed 's/^/  /'
# The command's own exit status decides, not the status of whatever reads its output: piping this
# through `tail` would have made a failed rollout report as a pass, because a pipeline exits with its
# last command's status. The deadline is 30 minutes because the first pull of this image is 14 GB and
# took ten minutes on its own the first time it ran here.
if kubectl -n "$NS" rollout status deploy/$APP --timeout=1800s > /tmp/inference-rollout.log 2>&1; then
  tail -2 /tmp/inference-rollout.log | sed 's/^/  /'
  pass "the deployment rolled out and its readiness probe passed"
else
  fail "the deployment did not become ready"
  tail -6 /tmp/inference-rollout.log | sed 's/^/  /'
  kubectl -n "$NS" get pods -o wide | sed 's/^/  /'
  kubectl -n "$NS" describe pod -l app=$APP 2>/dev/null | tail -25 | sed 's/^/  /'
  exit "$FAIL"
fi

pod=$(kubectl -n "$NS" get pods -l app=$APP --field-selector=status.phase=Running \
        -o jsonpath='{.items[0].metadata.name}')
node=$(kubectl -n "$NS" get pod "$pod" -o jsonpath='{.spec.nodeName}')
gpu=$(kubectl -n "$NS" get pod "$pod" -o jsonpath='{.spec.containers[0].resources.limits.nvidia\.com/gpu}')
if [ "$gpu" = "1" ]; then
  pass "$pod runs on $node holding nvidia.com/gpu=$gpu"
else
  fail "the pod does not hold a GPU (limit=$gpu) -- it may have been scheduled elsewhere"
fi

say "2. the model the API will name"
models=$(kubectl -n "$NS" exec "$pod" -c vllm -- python3 -c '
import json, urllib.request
print(json.dumps(json.load(urllib.request.urlopen("http://127.0.0.1:8000/v1/models", timeout=30))))
' 2>/dev/null)
if printf '%s' "$models" | grep -q '"id": *"qwen-small"'; then
  pass "GET /v1/models lists qwen-small"
else
  fail "the served model name is not qwen-small: $models"
fi

say "3. real inference, not a health endpoint"
answer=$(ask "$pod" "Reply with exactly one word: pong")
if [ -n "$answer" ] && ! printf '%s' "$answer" | grep -q '"error"'; then
  pass "a completion came back: $answer"
else
  fail "the chat completion returned nothing"
fi

if [ -z "$RECOVERY" ]; then
  say "4. recovery skipped (--no-recovery)"
else
  say "4. kill the worker and require serving capacity to come back"
  before=$(kubectl -n "$NS" get pod "$pod" -o jsonpath='{.metadata.uid}')
  kubectl -n "$NS" delete pod "$pod" --wait=false >/dev/null 2>&1
  say "  deleted $pod (uid ${before:0:8})"
  # A fresh pod has to pull nothing (the image is cached on the node) but must reload the weights.
  recovered=""
  for i in $(seq 1 100); do
    new=$(kubectl -n "$NS" get pods -l app=$APP --field-selector=status.phase=Running \
            --no-headers -o custom-columns='NAME:.metadata.name,READY:.status.containerStatuses[0].ready' 2>/dev/null \
          | awk '$2=="true" {print $1}' | head -1)
    if [ -n "$new" ] && [ "$new" != "$pod" ]; then recovered="$new"; break; fi
    sleep 6
  done
  if [ -n "$recovered" ]; then
    pass "a replacement pod is serving: $recovered"
    answer2=$(ask "$recovered" "Reply with exactly one word: pong")
    if [ -n "$answer2" ] && ! printf '%s' "$answer2" | grep -q '"error"'; then
      pass "the replacement serves inference too: $answer2"
    else
      fail "the replacement pod is ready but does not answer completions"
    fi
  else
    fail "no serving replacement appeared within 10 minutes"
    kubectl -n "$NS" get pods -o wide | sed 's/^/  /'
  fi
fi

printf '\nvllm backend on the T4: %d passed, %d failed\n' "$PASS" "$FAIL"
exit "$FAIL"