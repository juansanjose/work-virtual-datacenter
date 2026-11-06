#!/usr/bin/env bash
# Native Helm deployment: API + controller, no VLAB, CNI replacement or host networking.
set -euo pipefail
REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
CACHE=/srv/vdc/hedgehog/charts
mkdir -p "$CACHE"
# This profile's configuration names the adopted cluster's actual Kubernetes Service IP.
[[ $(kubectl -n default get service kubernetes -o jsonpath='{.spec.clusterIP}') == 10.233.0.1 ]]
kubectl get crd certificates.cert-manager.io >/dev/null
for chart in fabric-api fabric; do
  path="$CACHE/$chart-v0.144.1.tgz"
  if [[ ! -f "$path" ]]; then
    helm pull "oci://ghcr.io/githedgehog/fabric/charts/$chart" --version v0.144.1 --destination "$CACHE"
  fi
  case "$chart" in
    fabric-api) sha=7b5fac01b7d754d782d33c707be212ff53dfa4d1ffa1fde16616fbfb51861144 ;;
    fabric) sha=bddfeaad98787e99c2031bc541c035f4f9cc782634c6b78faaca98b3765bc0ae ;;
  esac
  printf '%s  %s\n' "$sha" "$path" | sha256sum --check
done
ca=$(mktemp)
trap 'rm -f "$ca"' EXIT
kubectl -n default get configmap kube-root-ca.crt -o jsonpath='{.data.ca\.crt}' > "$ca"
helm upgrade --install hedgehog-api "$CACHE/fabric-api-v0.144.1.tgz" \
  --namespace hedgehog --create-namespace --atomic --wait --timeout 3m
helm upgrade --install hedgehog-config "$REPO/platform/hedgehog/support" \
  --namespace hedgehog --set-file "apiCA=$ca" --atomic --wait --timeout 3m
helm upgrade --install hedgehog "$CACHE/fabric-v0.144.1.tgz" \
  --namespace hedgehog --values "$REPO/platform/hedgehog/values.yaml" --atomic --wait --timeout 5m
# The chart mounts config from a separate release and has no checksum annotation hook.
# Restart after upgrades so a changed configuration is actually read by the controller.
kubectl -n hedgehog rollout restart deployment/hedgehog-fabric-ctrl
kubectl -n hedgehog rollout status deployment/hedgehog-fabric-ctrl --timeout=90s
kubectl -n hedgehog get deployment,pods,certificate

kubectl -n hedgehog wait fabriccontroller default --for=condition=Ready --timeout=90s
kubectl apply -f "$REPO/platform/hedgehog/fabric.yaml"
kubectl apply -f "$REPO/platform/hedgehog/demo-vpc.yaml"
