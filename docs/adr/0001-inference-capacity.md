# ADR 0001: a declarative InferenceCapacity contract with swappable backends

Status: accepted, 2026-11-04. Scope: use case 2 (Together AI, declarative inference capacity).

## Context

The requirement is that a consumer declares the inference capacity it needs and never submits a
backend-specific manifest: no Deployment, no Ray cluster, no vLLM arguments. Two backends must sit
behind that one contract (direct vLLM, and KubeRay/Ray Serve), and the platform must be able to pick
between them without the consumer's object changing.

The platform this runs on: one T4, passed through to `k8s-w1`, one GPU allocatable. That single fact
drives several decisions below, because a controller that assumes elasticity it does not have produces
errors instead of answers.

## Decision

**One namespaced CRD, `InferenceCapacity` (`inference.vdc.example.com/v1alpha1`), with `spec.backend`
as a preference and `status.backend` as the truth.** `auto` lets the controller choose among paths
validated on the platform; naming a backend pins it; naming one this controller cannot drive is an
error, never a silent fallback.

**Capacity is checked before anything is created.** The controller counts advertised
`nvidia.com/gpu` minus what non-terminal pods already hold, excluding the pods belonging to the request
itself. If the request does not fit, the answer is a `CapacityAdmitted=False, reason=InsufficientCapacity`
condition with the numbers in the message. It is not a Deployment that sits Pending.

**Readiness is the definition of capacity.** A worker counts as capacity only when its readiness probe
passes, and that probe is vLLM's `/health`, which reports 200 only after the weights are loaded and the
engine serves. `Running` is not capacity; a pod that is running while it loads is a pod that cannot
answer.

**`strategy: Recreate` for the vLLM backend.** The GPU is a singleton. A rolling update asks the
scheduler for a second `nvidia.com/gpu` while the old pod holds the only one, so the new pod waits
forever and the old one is never terminated.

**The simulator exists, and is always labelled.** `status.simulated` is written from the backend's own
report, and `auto` never selects the simulator. A simulated capacity result that reads like a measured
one is the most expensive kind of lie in this domain, because it looks like a working platform.

**Conditions carry `observedGeneration`.** A consumer must be able to distinguish "the controller has
seen my change and is working on it" from "the controller has not got there yet", and a status without
that field cannot express the difference.

**History is appended, not overwritten.** Every lifecycle transition is appended to `status.history`
(bounded at 32 entries), because the interesting question after an incident is what happened, and a
single `phase` field answers only what is happening now.

## Consequences

- The consumer's object is backend-independent. Adding Ray Serve is a new adapter behind `Adapter`, not
  a change to the API.
- A request that does not fit is *observable*. This is the difference between a platform that refuses
  and a platform that appears to be thinking.
- Each scale-up from zero re-downloads about 1 GB of weights, because the cache is an `emptyDir` that
  dies with the pod. That is a deliberate first choice (no cache to size, invalidate or corrupt) and a
  known cost: a scale cycle from zero costs minutes. A `proxmox-nfs` claim is the next step if that
  cost matters, and it is already the cluster's default StorageClass.
- The controller runs as a plain binary, from the host against the cluster, because this lab has **no
  image registry** to push to. It reads `rest.InClusterConfig` first and falls back to kubeconfig, so
  deploying it as a pod is a manifest, not a rewrite, once a registry exists. This is a deviation from
  the plan's "established lifecycle owner" and it is stated rather than hidden.

## Alternatives rejected

**A Deployment template in the CRD (i.e. "here is my pod spec").** That is just a Deployment with extra
steps, and it makes the consumer responsible for backend choices.

**No CRD; a Go CLI that creates Deployments.** Simpler, and it is what the earlier step did. It cannot
express desired state, so nothing reconciles after a restart and nothing reports drift.

**controller-runtime and codegen.** Correct for a project with several CRDs and versions. For one
resource, a dynamic client with explicit parsing is less machinery, and the parsing is unit-testable
without a cluster. This trade should be revisited at the second CRD.

**Elastic capacity: request N, let the controller find N GPUs across nodes.** Not implementable on one
GPU, and claiming it would be exactly the "simulated placement presented as measured" failure the plan
warns about. The controller reports the refusal and the numbers instead.

**Polling the backend's health in the controller instead of using a readiness probe.** A probe is
enforced by the kubelet and survives the controller; a poll is a second opinion that disagrees with the
first one at the worst moment.