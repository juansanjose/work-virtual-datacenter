# Use case 2: declarative inference capacity and recovery

Together AI's question is not "can you run a model", it is "can you declare capacity, have it
reconciled, and survive a worker dying". This page records what is built, what is measured, and what
is not yet there. Two pieces exist: a real backend on the one T4, and the versioned API contract. The
controller that joins them is next, and nothing below pretends otherwise.

```bash
bin/inference-backend-up.sh          # deploy vLLM on the T4, serve, kill it, serve again
kubectl apply --dry-run=server -f use-cases/together-inference-capacity/api/crd.yaml
```

## 1. The backend, measured on the T4

`k8s-w1` (VM 101, with the T4 passed through at `3b:00.0`) advertises `nvidia.com/gpu=1`. The
`gpu-operator`'s CUDA validator on that node completed with exit 0, which is the driver's own opinion
rather than mine.

`use-cases/together-inference-capacity/backends/vllm/deployment.yaml` runs
`vllm/vllm-openai`, **pinned by digest** (`v0.11.2`, `sha256:47a9896f8681…`), serving
`Qwen/Qwen2.5-0.5B-Instruct` under the OpenAI-compatible name `qwen-small`.

`bin/inference-backend-up.sh`, **6 checks, 0 failures** (`docs/evidence/together-vllm-t4.txt`):

| check | what it establishes |
|---|---|
| the pod is admitted with `nvidia.com/gpu: 1` on `k8s-w1` | the resource is real and the scheduler agrees |
| the readiness probe passes | weights are loaded and the engine serves, not merely a running container |
| `GET /v1/models` lists `qwen-small` | the name the declarative contract will use is the name it answers to |
| a chat completion returns tokens (`PONG!`, 4 tokens) | this is inference, not a health endpoint |
| the worker is deleted | the death is caused, because recovery is a claim about what happens |
| a replacement serves inference again | capacity came back, and came back *working* |

Two details that are not decoration:

- **`strategy: Recreate`.** The GPU is a singleton. A rolling update asks the scheduler for a second
  `nvidia.com/gpu` while the old pod holds the only one, and the result is a pod Pending forever while
  the old one is never terminated.
- **`--gpu-memory-utilization 0.60`.** The T4 is also the VM's display device; taking all 16 GiB leaves
  the driver nothing.

The first pull of that image is 14,014,946,334 bytes and took 9m59.81s according to the kubelet's own
event. That is why the deploy script's deadline is 30 minutes and why the first version of this script
reported a false failure: it waited 10 minutes and the pull alone consumed them.

## 2. The API contract

`use-cases/together-inference-capacity/api/crd.yaml` defines `InferenceCapacity` (`inference.vdc.example.com/v1alpha1`,
short name `icap`). It is the contract the controller will implement, and it was written so that the
hard parts are visible in the schema rather than in controller code:

| field | why it is there |
|---|---|
| `spec.model` / `spec.servedName` | the weights identifier and the name callers use are different things, because a run may redeploy a different revision of the same model |
| `spec.backend: auto\|vllm\|ray\|simulator` | a preference, not a promise; `simulator` exists so simulated capacity can never be mistaken for measured capacity, and `status.simulated` is what a reviewer reads |
| `spec.capacity.replicas` | desired workers; on one T4 the honest maximum is 1, and the controller must report insufficient capacity rather than quietly deploy fewer |
| `spec.resources.gpu` | `nvidia.com/gpu` is in the contract because it is the resource that can be scarce |
| `spec.topology.nodeSelector` | where capacity may land, expressed as labels so the contract does not depend on one cluster's vocabulary |
| `spec.serviceObjective` | `maxTimeToReadySeconds` and a p95 latency target, declared **before** the run, because a service objective invented after a measurement is not an objective |
| `status.conditions[].observedGeneration` | separates "the controller has seen my change" from "it has not got there yet" |
| `status.history[]` | transitions are appended, not overwritten, so a review sees what happened rather than the latest state |

The schema was exercised against the API server, not just read: install, then

- a valid request is accepted;
- `backend: tensorrt` is refused: `Unsupported value: "tensorrt": supported values: "auto", "vllm", "ray", "simulator"`;
- `replicas: 99` is refused: `should be less than or equal to 8`;
- a missing `serviceObjective` is refused: `Required value`.

The CRD was then **removed again**, because a CustomResourceDefinition with no controller accepts
objects and silently does nothing, and leaving one installed would be exactly the kind of decorative
API this project is supposed to avoid.

## 3. What is not built

The controller. `use-cases/together-inference-capacity/internal/controller/` does not exist yet, and
until it does:

- nothing reconciles an `InferenceCapacity`; the backend is deployed by a script
- no scale, delete, or insufficient-capacity path exists
- nothing measures latency before and after a placement decision, so no rebalance policy is claimed
- the two adapter contract (vLLM and KubeRay/Ray Serve behind one API) is a schema decision so far,
  not an implementation

## 4. The honest boundary of the GPU claim

A single T4 validates real inference and recovery within its capacity. Multi-worker GPU failover,
fleet-level utilisation and any placement result that depends on more than one GPU are **not**
measured here and are not claimed. Those need GPUs that this host does not have free: VMs 101 and 102
hold 96 GiB of its 125 GiB, and the inference that works today is the T4 passed through to VM 101.

## What the walkthrough looks like when the controller lands

A consumer writes one object:

```yaml
apiVersion: inference.vdc.example.com/v1alpha1
kind: InferenceCapacity
metadata: {name: qwen-small, namespace: inference}
spec:
  model: Qwen/Qwen2.5-0.5B-Instruct
  capacity: {replicas: 1}
  resources: {gpu: 1}
  serviceObjective: {maxTimeToReadySeconds: 300, p95LatencyMs: 2000}
```

and gets capacity, conditions with observedGeneration, a lifecycle history, and a service endpoint,
without ever submitting a Deployment, a Ray cluster or a backend-specific manifest. That sentence is
the goal; the controller is what makes it true.