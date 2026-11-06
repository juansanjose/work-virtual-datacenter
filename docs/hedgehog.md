# Hedgehog on the existing Kubernetes cluster

Hedgehog v0.144.1 is installed as a native Helm application on the adopted three-node Kubernetes
cluster. The controller runs in namespace `hedgehog`, with no node selector or node affinity.
Kubernetes schedules its pod on an eligible node and can replace it elsewhere if that node fails.
The upstream chart uses a single controller and Recreate updates; this is not an HA claim or a
DaemonSet intended to run one copy on every node.

The controller and CRDs expose Hedgehog's fabric and VPC APIs. This install does not replace
Calico, enroll switches, start switch VMs, install a DHCP server or create a gateway dataplane.
Lustre and VMs 100–102 remain running; no VM capacity was changed for this deployment.

## Use it

On servidor:

```bash
cd /root/work/virtual-datacenter
export KUBECONFIG=/root/kube/existing-cluster.conf
helm list -n hedgehog
kubectl -n hedgehog get pods
kubectl -n hedgehog get fabriccontrollers
kubectl get fabrics,ipv4namespaces,vlannamespaces,vpcs
make verify-hedgehog
```

The sample VPC `vdc-demo` describes subnet `10.80.0.0/24`, gateway `10.80.0.1` and VLAN 100,
within fabric `vdc-lab`. Its gateway and topology labels were added by the admission webhook.
It is an API object, not a working traffic path: no server or switch is attached to it.
Edit `platform/hedgehog/demo-vpc.yaml` and apply it to practise the intent API.
Upstream currently validates fabric resources only in Kubernetes namespace `default`; the controller's
pods, configuration and certificates are in `hedgehog`.

## Reproduce

```bash
make hedgehog-up
make verify-hedgehog
```

`bin/deploy-hedgehog.sh` installs three releases: upstream `hedgehog-api`, the local support chart
`hedgehog-config`, and upstream `hedgehog`. Charts are pinned to v0.144.1 and verified against
recorded archive SHA256 values. The controller image is pinned by digest in
`platform/hedgehog/values.yaml`. Existing cert-manager provides the admission webhook certificate;
its release is not changed. The support chart copies the existing Kubernetes API's public CA.
The profile checks the cluster's API Service IP before installing because the reviewed configuration
names `10.233.0.1`. Review the configuration before targeting another cluster.

Requests are 500m CPU / 256 MiB and limits 2 CPU / 2 GiB. Gateway support is off. The installer restarts
the controller on upgrade because the upstream chart does not track changes in the separately mounted
configuration. Its resulting brief unavailability affects Hedgehog admission, not ordinary pod networking.

Upstream requires nonempty registry credential files even with no agents. The initial attempt with empty
anonymous credentials failed startup. The support chart therefore supplies explicitly named **API-only
bootstrap placeholders**, not valid GHCR credentials. Replace the registry/provisioning configuration and
supply real switch credentials before enrolling any agent; the current profile does not support enrollment.
No private key or real registry password is stored in this repository.

`bin/verify-hedgehog.sh` checks Helm release status, controller initialization, readiness, image pinning,
placement configuration, VPC persistence, and actual webhook rejection of VLAN 3001. The invalid request
uses server-side dry run and leaves the sample intact. Captured results are in
`docs/evidence/hedgehog-native.txt`. This is a controller/API exercise; switch agent convergence, DHCP,
VPC isolation and packet forwarding are not verified.

## Stop it

```bash
make hedgehog-down
```

This removes the controller and configuration releases while retaining `hedgehog-api` and the fabric/VPC
objects. Do not uninstall the API release casually: its chart manages CRDs as templates, so uninstalling it
also deletes stored Hedgehog objects cluster-wide. Re-run `make hedgehog-up` to restore the controller.

## Sources

- [Architecture](https://docs.hedgehog.cloud/latest/architecture/overview/): Kubernetes APIs plus separate switch agents.
- [Pinned controller chart source](https://github.com/githedgehog/fabric/tree/v0.144.1/config/helm/fabric).
- [Pinned configuration schema](https://github.com/githedgehog/fabric/blob/v0.144.1/api/meta/types.go).
- [VLAB](https://docs.hedgehog.cloud/latest/vlab/overview/): a separate VM-based whole-fabric exercise.

The VLAB route was investigated first; hhfab v0.51.4 was downloaded and checksum-verified on the host.
No VLAB was started. The user's requested Helm deployment superseded that approach.
