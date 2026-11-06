#!/usr/bin/env bash
# API/controller checks, including a server-side admission negative control. No datapath claim.
set -euo pipefail
REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
kubectl -n hedgehog wait fabriccontroller default --for=condition=Ready --timeout=90s
helm list -n hedgehog -o json | python3 -c '
import json,sys
releases={r["name"]:r for r in json.load(sys.stdin)}
for name in ("hedgehog-api","hedgehog-config","hedgehog"):
    assert releases[name]["status"]=="deployed", name
print("PASS: three Helm releases deployed")
'
kubectl -n hedgehog get deployment hedgehog-fabric-ctrl -o json | python3 -c '
import json,sys
obj=json.load(sys.stdin); spec=obj["spec"]["template"]["spec"]
assert obj["status"].get("readyReplicas")==1
assert not spec.get("nodeSelector") and not spec.get("affinity"), "unexpected node pinning"
assert "@sha256:" in spec["containers"][0]["image"], "image is not pinned"
print("PASS: ready controller, pinned image, scheduler chooses placement")
'
kubectl get vpc vdc-demo -n default -o json | python3 -c '
import json,sys
vpc=json.load(sys.stdin)
assert vpc["spec"]["subnets"]["demo"]["subnet"]=="10.80.0.0/24"
assert vpc["spec"]["subnets"]["demo"]["vlan"]==100
assert vpc["spec"]["topology"]["fabric"]=="vdc-lab"
print("PASS: example VPC persisted and read back through the API")
'
if error=$(sed 's/vlan: 100/vlan: 3001/' "$REPO/platform/hedgehog/demo-vpc.yaml" | kubectl apply --dry-run=server -f - 2>&1); then
  echo 'FAIL: invalid VLAN accepted'; exit 1
fi
grep -q 'admission webhook.*denied the request' <<< "$error"
grep -q '3001' <<< "$error"
printf '%s\n' "$error"
echo 'PASS: admission rejects invalid VLAN (server-side dry run; example unchanged)'
kubectl -n hedgehog get pods -o wide
kubectl -n default get fabrics,ipv4namespaces,vlannamespaces,vpcs
