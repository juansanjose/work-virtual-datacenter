# Hedgehog: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.


Run [the connection setup](../connections.md) first. Hedgehog's controller watches network custom resources and
provides admission/defaulting. It runs as a normal Helm-managed Deployment in the existing cluster.
The scheduler chooses its node; it is not installed once per node. This lab has no enrolled Hedgehog
switch agents, so the API exercises below do not create a forwarding network.

## Find the releases and initialization result

```bash
helm list -n hedgehog
kubectl -n hedgehog get pods,deployments,certificates
kubectl -n hedgehog get fabriccontrollers
kubectl get fabrics,ipv4namespaces,vlannamespaces,vpcs
```

Expect releases hedgehog-api, hedgehog-config and hedgehog deployed, a ready controller, and a Ready
FabricController initialized at v0.144.1. The chart's APP VERSION display is not the authoritative binary
version; inspect the FabricController and pinned Deployment image.

The upstream chart uses one controller with Recreate updates. No node pinning lets Kubernetes reschedule
it; this is not a high-availability claim. The controller namespace is hedgehog, while the upstream API
currently requires fabric/VPC resources in Kubernetes namespace default.

## Read and test the example

```bash
cat platform/hedgehog/demo-vpc.yaml
kubectl get vpc vdc-demo -o yaml
make verify-hedgehog
```

Find subnet `10.80.0.0/24`, VLAN 100, the defaulted gateway `10.80.0.1` and topology labels. The verifier
checks Helm state, controller readiness/initialization, placement, image pinning and VPC readback. It then
submits VLAN 3001 with server-side dry run and requires actual admission rejection. Its printed Forbidden
message is the intended negative control; the overall script must still exit zero.

## Create your own small VPC

This creates an API object. The vdc-lab IPv4 pool is 10.80.0.0/16 and its VLAN pool is 100 through 199.
Keep VPC names at most 11 characters in this release. Use a free subnet/VLAN; the example below assumes
10.80.1.0/24 and VLAN 101 are not already allocated.

```bash
kubectl get vpcs -o yaml
cat > /tmp/vdc-tutorial-vpc.yaml <<'YAML'
apiVersion: vpc.githedgehog.com/v1beta1
kind: VPC
metadata:
  name: tut-vpc
  namespace: default
spec:
  topology: {fabric: vdc-lab, domains: [default]}
  ipv4Namespace: vdc-lab
  vlanNamespace: vdc-lab
  subnets:
    demo: {subnet: 10.80.1.0/24, vlan: 101}
YAML
kubectl apply --dry-run=server -f /tmp/vdc-tutorial-vpc.yaml
kubectl apply -f /tmp/vdc-tutorial-vpc.yaml
kubectl get vpc tut-vpc -o yaml
```

Pass means admission accepts it, adds defaults, and the persisted object reads back correctly. If the name
already exists, choose a new name instead of overwriting someone else's VPC. A duplicate subnet/VLAN should
be refused; resolve ownership before changing it. No ping result is expected because no server is attached.

Cleanup removes only your object, not the shared demo or its namespaces:

```bash
kubectl delete vpc tut-vpc
rm -- /tmp/vdc-tutorial-vpc.yaml
```

`make hedgehog-up` installs/upgrades and restarts the controller. `make hedgehog-down` removes runtime
but retains CRDs/data. Neither is needed for inspection. Uninstalling hedgehog-api deletes its CRDs and
stored objects; do not use that as tutorial cleanup. Actual switch enrollment also requires replacing the
explicit API-only registry placeholders with working provisioning/registry settings.

[Deployment and pins](../../hedgehog.md) · [Project index](../README.md)
