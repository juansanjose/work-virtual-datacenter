# Connect and inspect the lab

The R640 is `servidor`, running Proxmox. Its Kubernetes nodes are VMs; SONiC network labs run in Docker
on the host. Lustre runs in separate Proxmox guests. Your laptop checkout contains source; the host has
the infrastructure and credentials used by these exercises.

## Connect

On your laptop:

```bash
ssh r640
```

On servidor, in every new terminal:

```bash
cd /root/work/virtual-datacenter
export KUBECONFIG=/root/kube/existing-cluster.conf
kubectl config current-context
kubectl get nodes -o wide
```

You should see k8s-cp1, k8s-w1 and k8s-w2 Ready. If plain kubectl reports NotFound/discovery errors,
check `echo "$KUBECONFIG"`; the host's default kubeconfig does not select this cluster.
Do not replace it or delete discovery caches to fix a missing cluster selection.

## Find where something runs

The host's `vdc-cluster-forwarding.service` loads
[`cluster-forwarding.rules`](../../platform/host/cluster-forwarding.rules) at boot and after Docker
restarts. The rules cover the three Kubernetes guests and Lustre TCP traffic between VM130 and
its clients. Check the service status and the `VDC-CLUSTER-FWD` chain if those guests stop reaching
each other after a host restart.

```bash
qm list
free -h
zpool status -x
kubectl get pods -A
helm list -A
docker ps --format '{{.Names}}  {{.Status}}'
systemctl is-active vdc-worker vdc-temporal vdc-nats vdc-inference vdc-redfish
```

Proxmox IDs 100/101/102 are the adopted cluster, not disposable exercise guests. VMs 130/131/132 are
Lustre server/client guests. `clab-netlab-*` is Fabric A; `clab-fabricb-*` is the netlab Fabric B.
The VDC services run on the host under systemd, so they do not appear in `kubectl get pods`.

A Pod runs one or more containers. A namespace groups Kubernetes resources for a project.
`kubectl get pods -A` includes every namespace; plain `kubectl get pods` uses the current namespace,
usually default. An empty default namespace does not mean the other projects are absent.

## Restore the fabrics at boot

Run from the repository on the R640 to install the unit template and enable the three lab topologies.

```bash
install -m 0644 platform/systemd/vdc-fabric@.service platform/systemd/vdc-fabric-routes.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now vdc-fabric@{frr,netlab,fabric-b}.service vdc-fabric-routes.service
```

The units restore missing containerlab links from the checked-in topologies. Fabric A must be present
before the route service can install the routes between its loopbacks and Kubernetes.

## Run the baseline

```bash
make help
make gates
make verify-all
```

The baseline checks the FRR reference pair, Fabric A and VM102/node/headroom health. It does not run
all tests in the repository. The current VM102 check expects 24 GiB and at least 8 GiB host MemAvailable.
If that reserve check fails, stop adding workloads and inspect consumption. Do not lower the threshold.

A command's exit code is available immediately afterward with `echo $?`. Zero normally means success.
For the rollout CLI, 2 means verification failed and 3 means refused/invalid; individual subcommands and
scripts can define additional meanings. Read the message, not only the number.

## Find a failure

```bash
kubectl -n hedgehog get pods -o wide
kubectl -n hedgehog describe pod -l control-plane=ctrl
kubectl -n hedgehog logs deployment/hedgehog-fabric-ctrl --tail=40
journalctl -u vdc-worker -n 40 --no-pager
```

Change the namespace and workload for the project you are inspecting. `Running` with `0/1` ready is
not healthy. `Completed` can be correct for a Job. For a Pending pod, read Events in `describe` before
restarting anything. A node being Ready does not establish every application is ready.

## Record an exercise

For a script whose impact you have reviewed, keep its output outside tracked evidence until you have
read it:

```bash
mkdir -p /srv/vdc/tutorial-results
# Example of a read-only check, in Bash:
bash -o pipefail -c 'bin/verify-vm102.sh 2>&1 | tee /srv/vdc/tutorial-results/vm102.txt'
```

`pipefail` preserves failure when tee succeeds. Do not run every `verify-*` script in a loop: some
inject network failures, edit databases, consume events or restart services.

Cleanup: none for inspection commands. Close port-forwards with Ctrl+C in later tutorials.
[Project index](README.md) · [Recovery details](../vm102-recovery.md) · [Claim audit](../claims-audit.md)
