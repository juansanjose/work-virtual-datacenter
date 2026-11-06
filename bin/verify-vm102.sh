#!/usr/bin/env bash
# Read-only recovery checks; run on the Proxmox host.
set -euo pipefail
[[ $(qm status 102) == 'status: running' ]]
qm config 102 | grep -qx 'memory: 32768'
# Reserve 8 GiB for host services and bursts; this is a snapshot, not admission control.
awk '/MemAvailable:/ { if ($2 < 8*1024*1024) exit 1; found=1 } END { if (!found) exit 1 }' /proc/meminfo
kubectl --kubeconfig=/root/kube/existing-cluster.conf --request-timeout=15s get nodes -o json | python3 -c '
import json, sys
nodes = json.load(sys.stdin)["items"]
assert len(nodes) == 3, "expected three adopted nodes"
for n in nodes:
    conditions = {c["type"]: c["status"] for c in n["status"]["conditions"]}
    assert conditions.get("Ready") == "True", n["metadata"]["name"] + " is not Ready"
    assert conditions.get("MemoryPressure") == "False", n["metadata"]["name"] + " has memory pressure"
print("PASS: all three nodes Ready, no node memory pressure")
'
ssh -i /root/.ssh/kubeovn_lab -o BatchMode=yes -o ConnectTimeout=10 ubuntu@192.168.1.62 'set -e; systemctl is-active kubelet; free -h'
echo 'PASS: VM102 running with 32 GiB; host has at least 8 GiB available; guest reachable'
