#!/usr/bin/env bash
# Remove runtime only; retain CRDs and fabric/VPC objects, which Helm API uninstall would delete.
set -euo pipefail
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
helm uninstall hedgehog --namespace hedgehog --wait
helm uninstall hedgehog-config --namespace hedgehog --wait
echo 'Controller removed. hedgehog-api and fabric/VPC objects retained.'
