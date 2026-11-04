#!/usr/bin/env bash
# The two gaps left in use case 2: deletion *during* a failed operation, and a schema upgrade with live
# objects present.
#
#   tests/acceptance/inference-capacity/failure-and-upgrade.sh
#
# Part A uses a capacity whose backend cannot possibly start (a model that does not exist), so the object
# is mid-failure when it is deleted. The point is not that the delete works; it is that nothing is left
# behind, because a failed operation is exactly when orphaned capacity is easiest to create and hardest to
# notice.
#
# Part B applies a schema change to the CRD while a live object with status exists, and asserts the object
# survives with its status, that the new field is accepted, and that reconcile keeps tracking generations.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
cd "$REPO"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
NS=inference
PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); printf '  PASS  %s\n' "$*"; }
fail() { FAIL=$((FAIL + 1)); printf '  FAIL  %s\n' "$*"; }
say()  { printf '  %s\n' "$*"; }

cleanup() {
  kubectl -n "$NS" delete icap doomsday --wait=false >/dev/null 2>&1
  kubectl -n "$NS" delete icap survivor --wait=false >/dev/null 2>&1
  kubectl apply -f api/crd.yaml >/dev/null 2>&1
}
trap cleanup EXIT

printf '\n== A. a failed operation, deleted mid-failure ==\n'
kubectl -n "$NS" get icap doomsday >/dev/null 2>&1 && kubectl -n "$NS" delete icap doomsday --wait=false >/dev/null 2>&1
sleep 5
cat > /tmp/failing-icap.yaml <<YAML
apiVersion: inference.vdc.example.com/v1alpha1
kind: InferenceCapacity
metadata:
  name: doomsday
  namespace: $NS
spec:
  # A model that does not exist upstream: the engine fails during load, so the object is never Ready and
  # the deletion below happens while the operation is still failing.
  model: vdc-labs/this-model-does-not-exist
  servedName: doomsday
  backend: vllm
  capacity:
    replicas: 1
  resources:
    gpu: 1
  serviceObjective:
    maxTimeToReadySeconds: 120
    p95LatencyMs: 2000
YAML
./bin/vdc inference submit -f /tmp/failing-icap.yaml 2>&1 | sed 's/^/  /'

observed=""
for i in $(seq 1 24); do
  ph=$(kubectl -n "$NS" get icap doomsday -o jsonpath='{.status.capacity.phase}' 2>/dev/null)
  if [ -n "$ph" ] && [ "$ph" != "Ready" ]; then observed="$ph"; break; fi
  sleep 5
done
[ -n "$observed" ] && pass "the object is mid-operation and not Ready (phase ${observed})" \
  || fail "the object never left Pending/Ready, so this is not testing a failed operation"

# The failure has to be demonstrated, not assumed: a backend that failed and one that is merely slow look
# identical from the object alone, and only the pod tells them apart. A restart or a non-Running phase is
# the evidence; "Running with 0 restarts" is neither, so it is reported as such rather than counted as a pass.
failed=""
for i in $(seq 1 24); do
  pods=$(kubectl -n "$NS" get pods --no-headers 2>/dev/null | wc -l)
  [ "$pods" -lt 1 ] && { sleep 5; continue; }
  st=$(kubectl -n "$NS" get pods --no-headers 2>/dev/null | awk '{print $3}' | sort -u | tr '\n' ' ')
  restarts=$(kubectl -n "$NS" get pods --no-headers 2>/dev/null | awk '{print $4}' | sort -rn | head -1)
  restarts=${restarts:-0}
  if [ "$restarts" -gt 0 ] || ! printf '%s' "$st" | grep -qx "Running "; then
    failed="$pods pod(s), phase: $st, restarts: $restarts"
    break
  fi
  sleep 5
done
if [ -n "$failed" ]; then
  pass "the backend really is failing, not merely slow ($failed)"
else
  fail "the pod was still Running with 0 restarts after 120s, so the failure had not materialised"
fi

say "  deleting mid-failure:"
./bin/vdc inference delete doomsday 2>&1 | sed 's/^/    /'
gone=0
for i in $(seq 1 40); do
  kubectl -n "$NS" get icap doomsday >/dev/null 2>&1 || { gone=1; break; }
  sleep 5
done
[ "$gone" = 1 ] && pass "the object was removed, so the finalizer was released after compensation" \
  || fail "the object is stuck in deletion"

# Deletion is asynchronous: a pod in Terminating is on its way out, not orphaned, and counting it as a
# survivor would fail a healthy cleanup. Wait for the namespace to settle, then judge what is left.
leftover_pods=1
for i in $(seq 1 24); do
  leftover_deploy=$(kubectl -n "$NS" get deployment doomsday --no-headers 2>/dev/null | wc -l)
  leftover_svc=$(kubectl -n "$NS" get service doomsday --no-headers 2>/dev/null | wc -l)
  leftover_pods=$(kubectl -n "$NS" get pods -l app=doomsday --no-headers 2>/dev/null | wc -l)
  [ "$leftover_deploy" = "0" ] && [ "$leftover_svc" = "0" ] && [ "$leftover_pods" = "0" ] && break
  sleep 5
done
[ "$leftover_deploy" = "0" ] && pass "no Deployment left behind by the failed operation" || fail "a Deployment survived the deletion"
[ "$leftover_svc" = "0" ] && pass "no Service left behind" || fail "a Service survived the deletion"
[ "$leftover_pods" = "0" ] && pass "no pod left behind" || fail "$leftover_pods pod(s) still present 120s after the delete"

# Orphaned volumes are the expensive kind of leftover: they hold the pool and nothing points at them.
orphans=$(kubectl get pvc -A --no-headers 2>/dev/null | grep -ci doomsday || true)
[ "$orphans" = "0" ] && pass "no orphaned PersistentVolumeClaim" || fail "$orphans PVC(s) orphaned"

printf '\n== B. a schema upgrade with a live object ==\n'
cat > /tmp/survivor-icap.yaml <<YAML
apiVersion: inference.vdc.example.com/v1alpha1
kind: InferenceCapacity
metadata:
  name: survivor
  namespace: $NS
spec:
  model: Qwen/Qwen2.5-0.5B-Instruct
  servedName: survivor
  # The simulator: this half of the run is about schema and state, and a real model load would add ten
  # minutes without testing anything the upgrade is about.
  backend: simulator
  capacity:
    replicas: 1
  resources:
    gpu: 1
  serviceObjective:
    maxTimeToReadySeconds: 300
    p95LatencyMs: 2000
YAML
kubectl -n "$NS" delete icap survivor --wait=false >/dev/null 2>&1
sleep 5
./bin/vdc inference submit -f /tmp/survivor-icap.yaml 2>&1 | sed 's/^/  /'
ok=0
for i in $(seq 1 24); do
  [ "$(kubectl -n "$NS" get icap survivor -o jsonpath='{.status.capacity.phase}' 2>/dev/null)" = "Ready" ] && { ok=1; break; }
  sleep 5
done
[ "$ok" = 1 ] && pass "a live object exists with status (phase Ready, observedGeneration $(kubectl -n "$NS" get icap survivor -o jsonpath='{.status.observedGeneration}'))" \
  || fail "the object did not reach Ready"
[ "$(kubectl -n "$NS" get icap survivor -o jsonpath='{.status.simulated}' 2>/dev/null)" = "true" ] \
  && pass "the simulator is labelled simulated: true, as it must be" || fail "the simulated capacity is not labelled"

before=$(kubectl -n "$NS" get icap survivor -o jsonpath='{.status.capacity.phase}/{.status.service.endpoint}' 2>/dev/null)
say "  applying a schema change while the object lives: adding an optional spec.notes string"
python3 - <<'PY' > /tmp/crd-upgrade.yaml
import yaml
d = yaml.safe_load(open("api/crd.yaml"))
spec = d["spec"]["versions"][0]["schema"]["openAPIV3Schema"]["properties"]["spec"]["properties"]
spec["notes"] = {"type": "string", "maxLength": 200,
                 "description": "Free-form operator note. Added during a live schema upgrade to prove objects survive one."}
print(yaml.safe_dump(d, sort_keys=False))
PY
kubectl apply -f /tmp/crd-upgrade.yaml 2>&1 | sed 's/^/    /'
sleep 5
after=$(kubectl -n "$NS" get icap survivor -o jsonpath='{.status.capacity.phase}/{.status.service.endpoint}' 2>/dev/null)
[ "$before" = "$after" ] && pass "the live object kept its status across the schema change ($after)" \
  || fail "status changed across the schema change: $before -> $after"

kubectl -n "$NS" patch icap survivor --type=merge -p '{"spec":{"notes":"created during a live CRD upgrade","capacity":{"replicas":1}}}' >/dev/null 2>&1
notes=$(kubectl -n "$NS" get icap survivor -o jsonpath='{.spec.notes}' 2>/dev/null)
[ -n "$notes" ] && pass "the object accepts the field the upgrade added" || fail "the new field was rejected or dropped"

gen=$(kubectl -n "$NS" get icap survivor -o jsonpath='{.metadata.generation}' 2>/dev/null)
ok=0
for i in $(seq 1 24); do
  obs=$(kubectl -n "$NS" get icap survivor -o jsonpath='{.status.observedGeneration}' 2>/dev/null)
  [ "$obs" = "$gen" ] && { ok=1; break; }
  sleep 5
done
[ "$ok" = 1 ] && pass "reconcile kept tracking generations after the upgrade (gen $gen, observed $obs)" \
  || fail "generation $gen but observedGeneration $obs after the upgrade"

kubectl apply -f api/crd.yaml >/dev/null 2>&1
sleep 3
kubectl -n "$NS" get icap survivor >/dev/null 2>&1 && pass "the object still exists after the CRD was reverted" \
  || fail "reverting the CRD removed the object"

printf '\nfailure and upgrade acceptance: %d passed, %d failed\n' "$PASS" "$FAIL"
exit "$FAIL"