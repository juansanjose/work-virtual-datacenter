#!/usr/bin/env bash
# Deploy Nautobot into the adopted cluster, on Proxmox-backed storage, and load the fabric fixture.
#
# The second inventory profile: same fixture (inventory/fabric-a.yaml) as NetBox, separate namespace,
# so the two can be compared or torn down independently.
#
#   bin/deploy-nautobot.sh            # deploy and wait
#   bin/deploy-nautobot.sh --seed     # deploy, then load the fixture and read it back over the API
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
NS=nautobot
SECRET_DIR=/srv/vdc/nautobot          # on the Proxmox pool, with the rest of the lab's state
api_rc=0

say() { printf '  %s\n' "$*"; }

say "manifests (the namespace must exist before anything is created inside it)"
kubectl apply -f platform/nautobot/manifests.yaml 2>&1 | sed 's/^/  /'

say "secrets (generated once, never in git: $SECRET_DIR)"
mkdir -p "$SECRET_DIR" && chmod 700 "$SECRET_DIR"
for pair in "db-password:DB_PASSWORD" "secret-key:SECRET_KEY" "admin-password:SUPERUSER_PASSWORD" "api-token:SUPERUSER_API_TOKEN"; do
  key="${pair%%:*}"; file="$SECRET_DIR/$key"
  if [ ! -s "$file" ]; then
    case "$key" in
      admin-password) head -c 18 /dev/urandom | base64 | tr -d '/+=' | head -c 20 > "$file" ;;
      # Nautobot's `check --deploy` refuses a SECRET_KEY shorter than 50 characters.
      secret-key)     head -c 64 /dev/urandom | base64 | tr -d '\n' > "$file" ;;
      # A Nautobot API token is exactly 40 hex characters.
      api-token)      python3 -c "import secrets; print(secrets.token_hex(20), end='')" > "$file" ;;
      *)              head -c 48 /dev/urandom | base64 | tr -d '\n' > "$file" ;;
    esac
    chmod 600 "$file"
    say "generated $file"
  else
    say "$file already exists, left alone"
  fi
done

kubectl create secret generic nautobot-secrets -n "$NS" \
  --from-file=db-password="$SECRET_DIR/db-password" \
  --from-file=secret-key="$SECRET_DIR/secret-key" \
  --from-file=admin-password="$SECRET_DIR/admin-password" \
  --from-file=api-token="$SECRET_DIR/api-token" \
  --dry-run=client -o yaml | kubectl apply -f - 2>&1 | sed 's/^/  /'
kubectl -n "$NS" get secret nautobot-secrets >/dev/null 2>&1 \
  && say "secret nautobot-secrets is present" \
  || { say "secret nautobot-secrets is MISSING -- pods will never start"; exit 1; }

say "waiting for Nautobot (migrations on first start; the entrypoint fails hard if check --deploy fails)"
kubectl -n "$NS" rollout status deploy/nautobot --timeout=900s 2>&1 | sed 's/^/  /'
ready=$(kubectl -n "$NS" get pods -l app=nautobot --field-selector=status.phase=Running \
  -o jsonpath='{.items[?(@.status.containerStatuses[0].ready==true)].metadata.name}' 2>/dev/null | awk '{print $1}')
kubectl -n "$NS" get pods -o wide | sed 's/^/  /'
[ -n "$ready" ] || { say "Nautobot is not ready; logs:"; kubectl -n "$NS" logs deploy/nautobot --tail=30 | sed 's/^/  /'; exit 1; }

if [ "${1:-}" = "--seed" ]; then
  say "seeding from inventory/fabric-a.yaml"
  pod="$ready"
  python3 -c "import json,yaml; json.dump(yaml.safe_load(open('inventory/fabric-a.yaml')), open('/tmp/fabric-a.json','w'))"
  kubectl -n "$NS" cp /tmp/fabric-a.json "$pod:/tmp/fabric-a.json" -c nautobot >/dev/null
  kubectl -n "$NS" cp platform/nautobot/seed.py "$pod:/tmp/seed.py" -c nautobot >/dev/null
  kubectl -n "$NS" exec "$pod" -c nautobot -- nautobot-server shell -c "exec(open('/tmp/seed.py').read())" 2>&1 \
    | tee /tmp/nautobot-seed.out | sed 's/^/  /'
  token=$(grep -oE '^TOKEN=[[:alnum:]_.#-]+' /tmp/nautobot-seed.out | tail -1 | cut -d= -f2)
  if [ -n "$token" ]; then echo "$token" > "$SECRET_DIR/api-token"; chmod 600 "$SECRET_DIR/api-token"; say "API token stored in $SECRET_DIR/api-token"; fi

  say "reading the fixture back through the API"
  kubectl -n "$NS" cp platform/nautobot/verify-api.py "$pod:/tmp/verify-api.py" -c nautobot >/dev/null
  kubectl -n "$NS" exec "$pod" -c nautobot -- python /tmp/verify-api.py 2>&1 | sed 's/^/  /'
  api_rc=${PIPESTATUS[0]}
fi

say "where the data lives"
kubectl -n "$NS" get pvc | sed 's/^/  /'
ls -d /srv/k8s/nautobot-* 2>/dev/null | sed 's/^/  pool: /'
say "reach it: kubectl -n $NS port-forward svc/nautobot 8001:80   (admin password: $SECRET_DIR/admin-password)"
exit "${api_rc:-0}"
