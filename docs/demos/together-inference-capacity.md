# Use case 2: declarative inference capacity and recovery

The implemented `InferenceCapacity` API and controller reconcile requests into vLLM or Ray Serve backends on one T4. The exercises cover serving, scaling, objectives, deletion and failure recovery. Historical measurements below describe their original runs; see [current validation](../validation-2026-11-06.md) for the latest results.

Start with the [vLLM lab](../technologies/vllm/lab.md), then run the [KubeRay lab](../technologies/kuberay/lab.md) after releasing the GPU. These demonstrate the control-plane contract; fleet-wide GPU packing and physical-host provisioning are outside the implemented scope.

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

`api/crd.yaml` defines `InferenceCapacity` (`inference.vdc.example.com/v1alpha1`,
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

## 3. The controller, and what the acceptance proves

`tests/acceptance/inference-capacity/run.sh`, **22 checks, 0 failures**
(`docs/evidence/together-inference-capacity.txt`):

| step | what it proves |
|---|---|
| submit one object, wait | it reconciles into serving capacity: phase `Ready`, one ready worker, endpoint reported, `observedGeneration` caught up with `generation`, `Ready` condition with reason `Ready` |
| inference through the Service the controller created | `PONG!` came back over the Service the controller made, not over a hand-written manifest |
| scale to zero | the Deployment is scaled to 0, status reports 0 ready, and **no pod in the namespace holds a GPU any more** |
| scale back to one | capacity comes back to `Ready` with one worker |
| ask for two | `InsufficientCapacity` with `requested 2 GPU(s) for 2 worker(s), 1 available on nodes matching nvidia.com/gpu.product=Tesla-T4`, and **no two-worker Deployment was created** |
| restart the controller | deployments 1 before / 1 after, services 1 before / 1 after, object still reconciled: a restart duplicates nothing |
| delete | the object is removed (so the finalizer was released), and the Deployment and Service are gone |

Two things this run caught in the harness rather than in the controller, both worth knowing:

- **Waiting for `phase == Ready` is not waiting for capacity.** After scaling to zero, phase is `Ready`
  with 0 of 0 workers, so a check that reads only the phase is satisfied instantly by the state it was
  supposed to recover from. The step now waits for `ready == 1`.
- **`kubectl exec` without `-i` attaches no stdin**, so a completion probe written as
  `python3 - <<PROGRAM` reads nothing and looks like a model returning no tokens. The probes pass the
  program with `-c` and the prompt in argv.

A unit test also caught a controller bug worth naming: the deployment merge indexed `Containers[0]` on an
existing Deployment, which panics on any Deployment that is not ours (no containers). In a controller that
is a crash loop on one bad object that takes every other object's reconcile with it. The merge now
replaces the template when it cannot compare.

## 3a. Where it lives, and why there

`api/v1alpha1/` (types and parsing), `api/crd.yaml`, `internal/capacity/backend/` (the `Adapter` seam, the
vLLM adapter, the labelled simulator), `internal/capacity/controller/` (reconcile loop and GPU
accounting), `cmd/vdc/inference.go` (controller / once / submit / status / delete), and
`tests/acceptance/inference-capacity/run.sh`.

The packages are at the repository root because Go's `internal/` rule forbids `cmd/` from importing them
anywhere else, and the plan asks for `api/` and `internal/controller/` at the root in any case.

It runs as `platform/systemd/vdc-inference.service` (`Restart=always`, logging to
`/srv/vdc/inference-controller.log`), not as a pod, because **this lab has no image registry to push to**.
The binary reads `rest.InClusterConfig` first and falls back to a kubeconfig, so deploying it in-cluster
is a manifest away once a registry exists. That deviation is stated here rather than buried.

## 3b. Still not built, and not claimed

- **Ray Serve, completed**: `spec.backend: ray` now provisions a KubeRay `RayService` with the same object,
  the same status shape and the same conditions, and `tests/acceptance/inference-capacity/ray.sh` passes
  13/13 (`docs/evidence/together-ray-backend.txt`). It is slower: 525s to ready, because the pinned Ray
  image carries no torch or transformers and the app installs them on first start. Two KubeRay traps are
  recorded in that evidence: a readiness probe that waits for the Serve proxy that only exists after Serve
  deploys (a deadlock), and `runtime_env.working_dir` refusing a container path.
- **Latency, done and enforced**: `vdc inference bench` measures a declared workload at a chosen
  concurrency, records p50/p95/max with the workload that produced them into
  `status.service.measurement`, and the *controller* grades it against `spec.serviceObjective.p95LatencyMs`
  (`ServiceObjectiveMet` with `LatencyExceeded` and both numbers when it fails).
  `tests/acceptance/inference-capacity/latency.sh` passes 9/9 (`docs/evidence/together-latency-objective.txt`).
  Measured tradeoff on this T4: c=1 gives p50 112ms / p95 176ms at 7.98 req/s; c=4 gives p50 200ms /
  p95 201ms at 19.95 req/s, so 2.5x throughput for 25ms of p95. What is *not* claimed: anything
  cross-node, because there is one GPU.
- **Multi-GPU placement, fragmentation and fleet utilisation.** One GPU.
- **Time to ready is 423s**, dominated by vLLM compiling kernels and loading weights on a T4, and every
  scale-up from zero re-downloads about 1 GB because the cache is an `emptyDir`. A `proxmox-nfs` claim for
  the weights is the obvious next improvement.

## 3c. Failure, deletion and upgrade (plan items 5 and 7)

`tests/acceptance/inference-capacity/failure-and-upgrade.sh`, 13/13
(`docs/evidence/together-failure-and-upgrade.txt`):

- **deletion during a failed operation**: a capacity whose model does not exist fails for real (restarts > 0),
  and deleting it mid-failure removes the object, the Deployment, the Service and the pod, and leaves no
  orphaned claim. The half a cluster cannot produce easily, a `Delete` that errors, is a unit test: the
  finalizer is **not** released, `Reconcile` returns the error, and the object carries `DeleteFailed`.
  Releasing a finalizer on a failed teardown turns capacity into an orphan nothing points at.
- **a schema upgrade with live objects**: an optional field was added to the CRD while a Ready object
  existed; the object kept its status and endpoint, accepted the new field, kept reconciling
  (`generation 2`, `observedGeneration 2`), and survived the CRD being reverted (Kubernetes prunes the
  now-unknown field, which is why that is asserted rather than assumed).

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