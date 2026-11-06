# Lustre CSI: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.


Run [the connection setup](../connections.md) and inspect [Lustre](../lustre/lab.md) first. CSI is the interface a
Kubernetes storage driver uses to mount volumes for pods. This project's HPE Lustre CSI evaluation uses
a pre-created filesystem and a static PV, not dynamic filesystem provisioning.

This is the exception to the adopted-cluster tutorials. The recorded driver matrix covers Kubernetes
1.29 through 1.34; the adopted cluster is 1.36 and its nodes lack the required Lustre client modules.
The existing evaluation instead uses a pinned k3s on Lustre client guest 132. Do not apply these manifests
to the adopted cluster and expect them to supply the host kernel modules.

## Check the prerequisites

```bash
bin/verify-vm102.sh
ssh -i /root/.ssh/kubeovn_lab rocky@192.168.1.132 'free -h; uname -r; systemctl is-active k3s; findmnt -t lustre'
ssh -i /root/.ssh/kubeovn_lab rocky@192.168.1.131 'findmnt -t lustre'
```

The default post-evaluation state is k3s stopped/disabled on 132. This tutorial starts it and uses extra
memory inside that guest. It also releases 132's plain Lustre mount, so reserve the client for the exercise.
Client 131 must retain its mount so the test can independently read the pod's bytes.

## Run the evaluation

On servidor:

```bash
bin/lustre-csi-lab-up.sh
```

The script installs/starts its pinned k3s when needed, fetches a dedicated kubeconfig, installs the node
plugin and static volume, and exercises a write/unmount/remount/read cycle. It can take time if packages,
images or modules are not cached. Read the output; this script uses step messages rather than a universal
counted PASS summary. Inspect the dedicated cluster afterward:

```bash
kubectl --kubeconfig=/srv/vdc/lustre-csi-lab/kubeconfig.yaml get nodes
kubectl --kubeconfig=/srv/vdc/lustre-csi-lab/kubeconfig.yaml get pods -A
kubectl --kubeconfig=/srv/vdc/lustre-csi-lab/kubeconfig.yaml get pv,pvc
```

Expected results are a ready node/plugin, a bound static volume and claim, identical nonempty file hashes
from the pod and other client, and no stale driver mount after its test pods finish. The remount must return
the original bytes. A bound PVC without a successful mount and read is insufficient.

## Tear it down and return to the adopted cluster

```bash
bin/lustre-csi-lab-down.sh
export KUBECONFIG=/root/kube/existing-cluster.conf
kubectl get nodes
ssh -i /root/.ssh/kubeovn_lab rocky@192.168.1.132 'systemctl is-active k3s; systemctl is-enabled k3s; findmnt -t lustre'
```

Expect k3s inactive and disabled, the evaluation kubeconfig removed and no driver mount left. Inactive
systemctl checks return nonzero, which is expected here. Server 130 and plain client 131 remain available.
Teardown preserves the filesystem; static test data may remain on it. A failed SSH stop must leave the
kubeconfig available for recovery rather than falsely report a completed shutdown.
Do not use `--keep-k3s` when you want to release the evaluation runtime.

This does not test dynamic provisioning, multiple Kubernetes client nodes, snapshots, quotas or driver
crash recovery during unmount. [Evaluation detail](../../lustre-csi.md) · [Project index](../README.md)
