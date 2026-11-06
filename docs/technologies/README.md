# Learn the virtual datacenter

Start with [connections and ownership](connections.md). Each folder has a narrative article and a runnable lab. Implementation stays in its existing source directory. Read [the dated validation record](../validation-2026-11-06.md) before interpreting an older evidence file as current state.

| Technology | Explanation | Exercise |
|---|---|---|
| FRR | [Article](frr/article.md) | [Lab](frr/lab.md) |
| SONiC | [Article](sonic/article.md) | [Lab](sonic/lab.md) |
| containerlab | [Article](containerlab/article.md) | [Lab](containerlab/lab.md) |
| netlab | [Article](netlab/article.md) | [Lab](netlab/lab.md) |
| NetBox | [Article](netbox/article.md) | [Lab](netbox/lab.md) |
| Nautobot | [Article](nautobot/article.md) | [Lab](nautobot/lab.md) |
| Peering Manager | [Article](peering-manager/article.md) | [Lab](peering-manager/lab.md) |
| Jinja2 configuration rendering | [Article](jinja2/article.md) | [Lab](jinja2/lab.md) |
| Go rollout orchestration | [Article](go-rollout/article.md) | [Lab](go-rollout/lab.md) |
| Netmiko | [Article](netmiko/article.md) | [Lab](netmiko/lab.md) |
| Temporal | [Article](temporal/article.md) | [Lab](temporal/lab.md) |
| NATS JetStream | [Article](nats/article.md) | [Lab](nats/lab.md) |
| Kubernetes | [Article](kubernetes/article.md) | [Lab](kubernetes/lab.md) |
| NFS persistent storage | [Article](nfs/article.md) | [Lab](nfs/lab.md) |
| Slurm | [Article](slurm/article.md) | [Lab](slurm/lab.md) |
| Slinky | [Article](slinky/article.md) | [Lab](slinky/lab.md) |
| vLLM | [Article](vllm/article.md) | [Lab](vllm/lab.md) |
| KubeRay and Ray Serve | [Article](kuberay/article.md) | [Lab](kuberay/lab.md) |
| KubeVirt | [Article](kubevirt/article.md) | [Lab](kubevirt/lab.md) |
| Redfish and host lifecycle | [Article](redfish/article.md) | [Lab](redfish/lab.md) |
| Lustre | [Article](lustre/article.md) | [Lab](lustre/lab.md) |
| Lustre CSI | [Article](lustre-csi/article.md) | [Lab](lustre-csi/lab.md) |
| Software RDMA | [Article](rdma/article.md) | [Lab](rdma/lab.md) |
| Hedgehog | [Article](hedgehog/article.md) | [Lab](hedgehog/lab.md) |
| ATLAHS | [Article](atlahs/article.md) | [Lab](atlahs/lab.md) |
| NVIDIA GPU Operator | [Article](gpu-operator/article.md) | [Lab](gpu-operator/lab.md) |
| cert-manager | [Article](cert-manager/article.md) | [Lab](cert-manager/lab.md) |

After these labs, follow the [network change demo](../demos/exoscale-network-change.md) and [inference/control-plane demo](../demos/together-inference-capacity.md).

## Choose a learning path

For network automation, read FRR → containerlab → SONiC → netlab → NetBox → Jinja2 → Go rollout → Netmiko → Temporal → NATS. Use Nautobot and Peering Manager to compare inventory contracts. Finish with the network change demo.

For compute infrastructure, read Kubernetes → cert-manager/GPU Operator → NFS → Slinky/Slurm → vLLM → KubeRay → KubeVirt → Redfish. Lustre, CSI, software RDMA and ATLAHS are separate deeper exercises. Finish with the inference control-plane demo.

Hedgehog is a separate API lesson. Its admission checks complement the netlab forwarding exercises; its current profile does not manage those switches.
