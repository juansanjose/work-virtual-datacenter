# Request GPU inference with vLLM or Ray

Run [the connection setup](00-start.md) first. `InferenceCapacity` is this repo's custom API. A controller
turns a request into a vLLM Deployment or a RayService and reports capacity, an endpoint and conditions.
The adopted cluster exposes one usable T4, so run one GPU exercise at a time.

## Check capacity and controller ownership

```bash
kubectl get icap -A
kubectl -n inference get pods,deployments,services
kubectl get node k8s-w1 -o jsonpath='{.status.allocatable.nvidia\.com/gpu}{"\n"}'
systemctl is-active vdc-inference
```

Look for existing GPU users before submitting. The controller is a host systemd service, not a pod.
A request being accepted by Kubernetes is not proof that a model loaded. On the tutorial check there were
no InferenceCapacity objects; that does not promise the GPU will be free later.

## Create one vLLM request

This consumes the T4 and can download large images/weights. Use a name not already present.

```bash
cat > /tmp/vdc-tutorial-inference.yaml <<'YAML'
apiVersion: inference.vdc.example.com/v1alpha1
kind: InferenceCapacity
metadata:
  name: tutorial-vllm
  namespace: inference
spec:
  model: Qwen/Qwen2.5-0.5B-Instruct
  servedName: tutorial-model
  backend: vllm
  capacity: {replicas: 1}
  resources: {gpu: 1, memory: 12Gi}
  topology:
    nodeSelector:
      nvidia.com/gpu.product: Tesla-T4
  serviceObjective:
    maxTimeToReadySeconds: 600
    p95LatencyMs: 2000
YAML
./bin/vdc inference submit -f /tmp/vdc-tutorial-inference.yaml
./bin/vdc inference status tutorial-vllm
kubectl -n inference get icap tutorial-vllm -o yaml
```

Repeat status while it starts. Success requires Ready capacity with one ready worker and observedGeneration
caught up, not just an existing CR. Inspect the workload Events/logs if it stays Pending or fails. The first
image pull can exceed ten minutes; do not create more requests to speed it up. Submit is create/idempotent;
it does not update the spec of an already existing object. Use kubectl apply/patch for intentional updates.

## Send a completion

In a second servidor terminal, repeat the kubeconfig setup, then:

```bash
kubectl -n inference port-forward svc/tutorial-vllm 18000:8000
```

In your original terminal:

```bash
curl --fail --silent --show-error http://127.0.0.1:18000/v1/models
curl --fail --silent --show-error http://127.0.0.1:18000/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{"model":"tutorial-model","messages":[{"role":"user","content":"Reply with one word: pong"}],"max_tokens":16,"temperature":0}'
```

Pass means models lists `tutorial-model` and the completion returns nonempty generated content. A successful
health probe alone does not prove inference. Stop the port-forward with Ctrl+C.

## Measure and release

```bash
./bin/vdc inference bench -name tutorial-vllm -requests 12 -concurrency 1 -no-record
./bin/vdc inference delete tutorial-vllm
kubectl -n inference get icap,pods,services
```

The benchmark creates request load; `-no-record` avoids writing measurements into CR status. Compare only
measurements with the same model, token budget, prompt and concurrency. Default benchmark mode records a
measurement that the controller uses to grade its objective. Delete through the API/controller so finalizers
can compensate; do not delete the namespace as a shortcut around stuck cleanup. Remove the scratch YAML.

## Full acceptance and the Ray backend

After releasing the GPU, run one advanced test at a time:

```bash
make acceptance-inference
make acceptance-inference-ray
make acceptance-inference-latency
make acceptance-inference-failure
```

These are mutation drills. The vLLM suite can remove the older standalone `vllm-qwen-small` backend and
restart controller processes; Ray/latency/failure suites also alter their test objects or controller/schema
state. Read the script before running it against a session with real inference users. Inspect
`systemctl is-active vdc-inference` afterward because systemd can restart a process the test kills.
Ray requires KubeRay and installs model dependencies at startup. It uses the same capacity contract with
`backend: ray`; it is an alternative exercise, not extra GPU capacity.

Expected results are each suite's zero-failure summary and its own test resources cleaned up. A simulator
backend can test reconciliation with simulated status; it does not serve real tokens or hold a real GPU.
[API and backend history](../demos/together-inference-capacity.md) · [Project index](README.md)
