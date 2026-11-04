#!/usr/bin/env bash
# Deploy NetBox into the adopted cluster, on Proxmox-backed storage.
#
# Idempotent: applies the manifests, creates the secrets only if they are absent, waits for the pod,
# and leaves existing data alone. Run it again after a manifest change and it updates in place.
#
#   bin/deploy-netbox.sh              # deploy and wait
#   bin/deploy-netbox.sh --seed       # deploy, then load inventory/fabric-a.yaml into NetBox
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
NS=netbox
SECRET_DIR=/srv/vdc/netbox          # on the Proxmox pool, with the rest of the lab's state

say() { printf '  %s\n' "$*"; }

# One deploy at a time (the same guard as its Nautobot twin): concurrent runs race for the same pod and
# the same Secret, and the loser execs into a pod that is already terminating.
mkdir -p "$SECRET_DIR" 2>/dev/null && chmod 700 "$SECRET_DIR" 2>/dev/null
LOCK="$SECRET_DIR/deploy.lock"
if ! mkdir "$LOCK" 2>/dev/null; then
  say "another deploy-netbox.sh is already running (lock held: $LOCK); refusing to race it"
  exit 1
fi
trap 'rmdir "$LOCK" 2>/dev/null' EXIT

say "manifests (the namespace must exist before anything is created inside it)"
kubectl apply -f platform/netbox/manifests.yaml 2>&1 | sed 's/^/  /'

say "secrets (generated once, never in git: $SECRET_DIR)"
mkdir -p "$SECRET_DIR" && chmod 700 "$SECRET_DIR"
for pair in "db-password:DB_PASSWORD" "secret-key:SECRET_KEY" "admin-password:SUPERUSER_PASSWORD"; do
  key="${pair%%:*}"; file="$SECRET_DIR/$key"
  # The admin password is the one a human needs to read back, so it is generated readably.
  if [ ! -s "$file" ]; then
    case "$key" in
      admin-password) head -c 18 /dev/urandom | base64 | tr -d '/+=' | head -c 20 > "$file" ;;
      *)              head -c 48 /dev/urandom | base64 | tr -d '\n' > "$file" ;;
    esac
    chmod 600 "$file"
    say "generated $file"
  else
    say "$file already exists, left alone"
  fi
done
# API token pepper: NetBox 4.5+ will not create a token without one, and the image takes a single
# pepper string through API_TOKEN_PEPPER_1 (the plural form expects a JSON map keyed by integer, which
# an environment variable cannot express). Generated once; changing it invalidates every token.
if [ ! -s "$SECRET_DIR/api-token-pepper" ]; then
  head -c 48 /dev/urandom | base64 | tr -d '\n' > "$SECRET_DIR/api-token-pepper"
  chmod 600 "$SECRET_DIR/api-token-pepper"
  say "generated $SECRET_DIR/api-token-pepper"
else
  say "$SECRET_DIR/api-token-pepper already exists, left alone"
fi

kubectl create secret generic netbox-secrets -n "$NS" \
  --from-file=db-password="$SECRET_DIR/db-password" \
  --from-file=secret-key="$SECRET_DIR/secret-key" \
  --from-file=admin-password="$SECRET_DIR/admin-password" \
  --from-file=api-token-pepper="$SECRET_DIR/api-token-pepper" \
  --dry-run=client -o yaml | kubectl apply -f - 2>&1 | sed 's/^/  /'
# A pod stuck in CreateContainerConfigError is this failing quietly: make the absence loud instead.
kubectl -n "$NS" get secret netbox-secrets >/dev/null 2>&1 \
  && say "secret netbox-secrets is present" \
  || { say "secret netbox-secrets is MISSING -- pods will never start"; exit 1; }

say "waiting for NetBox to serve (migrations + superuser on first start)"
# rollout status is the right question: after a spec change there can be an old failing pod and a new
# one doing migrations, and picking "the first pod with this label" can pick the corpse.
kubectl -n "$NS" rollout status deploy/netbox --timeout=600s 2>&1 | sed 's/^/  /'
ready=$(kubectl -n "$NS" get pods -l app=netbox --field-selector=status.phase=Running \
  -o jsonpath='{.items[?(@.status.containerStatuses[0].ready==true)].metadata.name}' 2>/dev/null | awk '{print $1}')
kubectl -n "$NS" get pods -o wide | sed 's/^/  /'
[ -n "$ready" ] || { say "NetBox is not ready; logs:"; kubectl -n "$NS" logs deploy/netbox --tail=25 | sed 's/^/  /'; exit 1; }

if [ "${1:-}" = "--seed" ]; then
  say "seeding from inventory/fabric-a.yaml"
  # Re-select the pod here rather than reuse the one chosen before the rollout: with more than one
  # deploy running, or a rollover in flight, the earlier choice can be a pod that is already
  # terminating, and the exec then dies with "command terminated with exit code 137".
  pod=$(kubectl -n "$NS" get pods -l app=netbox --field-selector=status.phase=Running \
    -o jsonpath='{.items[?(@.status.containerStatuses[0].ready==true)].metadata.name}' 2>/dev/null | awk '{print $1}')
  [ -n "$pod" ] || pod="$ready"
  [ -n "$pod" ] || pod=$(kubectl -n "$NS" get pods -l app=netbox --field-selector=status.phase=Running -o jsonpath='{.items[0].metadata.name}')
  # The pod has no YAML parser requirement of its own: the fixture is converted here and copied in.
  python3 -c "import json,yaml,sys; json.dump(yaml.safe_load(open('inventory/fabric-a.yaml')), open('/tmp/fabric-a.json','w'))"
  kubectl -n "$NS" cp /tmp/fabric-a.json "$pod:/tmp/fabric-a.json" -c netbox >/dev/null
  kubectl -n "$NS" cp platform/netbox/seed.py "$pod:/tmp/seed.py" -c netbox >/dev/null
  kubectl -n "$NS" exec "$pod" -c netbox -- /opt/netbox/venv/bin/python /opt/netbox/netbox/manage.py shell -c "exec(open('/tmp/seed.py').read())" 2>&1 | tee /tmp/netbox-seed.out | sed 's/^/  /'
  # Stop if the seed did not run: continuing turns one clear failure ("the exec died") into a cascade of
  # confusing ones ("container not found") from the API check that follows it.
  seed_rc=${PIPESTATUS[0]}
  if [ "$seed_rc" -ne 0 ]; then
    say "the seed did not complete (exit $seed_rc): the fixture was not loaded, so there is nothing to read back"
    exit "$seed_rc"
  fi
  # The API token is a credential: it goes beside the other secrets on the Proxmox pool, not in git.
  token=$(grep -oE '^TOKEN=[[:alnum:]_.#-]+' /tmp/netbox-seed.out | tail -1 | cut -d= -f2)
  # printf, not echo: a trailing newline in a secret file is a latent trap (it is exactly what
  # crash-looped the Nautobot container, whose entrypoint interpolates its token into a heredoc).
  if [ -n "$token" ]; then printf '%s' "$token" > "$SECRET_DIR/api-token"; chmod 600 "$SECRET_DIR/api-token"; say "API token stored in $SECRET_DIR/api-token"; fi

  say "reading the fixture back through the API (the check that matters)"
  kubectl -n "$NS" cp platform/netbox/verify-api.py "$pod:/tmp/verify-api.py" -c netbox >/dev/null
  kubectl -n "$NS" exec "$pod" -c netbox -- /opt/netbox/venv/bin/python /tmp/verify-api.py 2>&1 | sed 's/^/  /'
  api_rc=${PIPESTATUS[0]}
fi

say "where the data lives"
kubectl -n "$NS" get pvc | sed 's/^/  /'
ls -d /srv/k8s/netbox-* 2>/dev/null | sed 's/^/  pool: /'
say "reach it: kubectl -n $NS port-forward svc/netbox 8000:80   (admin password: $SECRET_DIR/admin-password)"
# With --seed the script's exit status is the API check's: a seed that cannot be read back is a failure.
exit "${api_rc:-0}"
