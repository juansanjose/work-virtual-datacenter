# Readiness checks for projects still planned

Run [the connection setup](00-start.md) first. These tracks are in the roadmap, but there is no completed
installation to operate through a tutorial. Reading a profile is not the same as deploying it.

| Track | What exists here | What must happen before an operational tutorial |
|---|---|---|
| NICo Infra Controller | `profiles/infra-controller.yaml`, ownership and dependency survey | Budget its isolated development stack; prove the chosen site/backend combination |
| BRAVE | `profiles/brave.yaml` | Separate suitable host/runtime and a measured resource window |
| DRANET and physical RDMA | DRANET v1.5.0 pinned; DRA, containerd/CDI and NRI requirements measured; software-RDMA exercise | Explicitly deploy and test allocation/networking, then provide real compatible RDMA endpoints |
| Fake GPU fleet | Plan for an isolated simulation profile | Verify coexistence with real GPU components and deploy the simulation explicitly |
| NCCL/PyTorch/MPI launch | Planned smoke-test track | Add runnable single-GPU and CPU MPI jobs with bounded claims |
| Run:ai, NVCF, KAI and related serving platforms | Plan/version notes and capacity estimates | Validate selected versions, resource budgets and a concrete deployment profile |
| Hedgehog whole fabric/VLAB | Native Helm controller/API is implemented separately | Enroll/provision actual switch agents or run a separately budgeted full virtual fabric |
| ATLAHS cluster integration and trace capture | Pinned toolchain and failed full reproduction | Finish an appropriate simulation, record provenance, then add a supported Job/trace workflow |

## Check the capabilities a future track would use

```bash
kubectl api-resources --api-group=resource.k8s.io
kubectl get runtimeclass
kubectl get nodes -o wide
make rdma-inventory
free -h
```

DRA resources being served means the API exists; it does not establish that a device driver, allocation
plugin or NRI integration works. A runtime version in NodeInfo is not its configuration; the current
[runtime and NRI measurements](../evidence/vdc-dranet.txt) inspect those separately. A T4 resource
count of one does not establish multi-GPU collective correctness.

Read [plan status](../plan-status.md), [compatibility](../compatibility.md), the relevant profile and
[operator ownership](../operator-ownership.md) before adding a track. Give it its own namespaces, device
ownership, resource budget and acceptance test. The existing cluster's Calico, GPU Operator and Slurm are
shared dependencies, not blank installations to replace.

Cleanup: none. These commands inspect readiness and do not install the planned products.
[Project index](README.md)
