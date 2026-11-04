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

# One deploy at a time. Two runs race for the same pod and the same Secret, and the loser execs into a
# pod that is already terminating ("command terminated with exit code 137", then "container not found").
# mkdir is atomic, so it is a lock without needing flock. The parent directory has to exist first, or
# the lock itself fails and the script refuses to run for the wrong reason.
mkdir -p "$SECRET_DIR" 2>/dev/null && chmod 700 "$SECRET_DIR" 2>/dev/null
LOCK="$SECRET_DIR/deploy.lock"
if ! mkdir "$LOCK" 2>/dev/null; then
  say "another deploy-nautobot.sh is already running (lock held: $LOCK); refusing to race it"
  exit 1
fi
trap 'rmdir "$LOCK" 2>/dev/null' EXIT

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

# Normalise every secret file: strip whitespace, including the trailing newline that `echo` leaves.
# This matters most for the API token, which the entrypoint interpolates into a Python heredoc: a
# newline there splits the heredoc and the container crash-loops with
# `SyntaxError: unterminated string literal`. (A `grep -q '^[0-9a-f]{40}$'` check does NOT catch it --
# grep ignores the trailing newline, which is how a bad value survived one deploy.)
for file in "$SECRET_DIR"/db-password "$SECRET_DIR"/secret-key "$SECRET_DIR"/admin-password "$SECRET_DIR"/api-token; do
  [ -s "$file" ] || continue
  # Unconditional rewrite. Comparing against `$(cat "$file")` would be pointless: command substitution
  # strips the trailing newline, so the two sides would compare equal and the strip would never run.
  printf '%s' "$(tr -d '[:space:]' < "$file")" > "$file"
done

# The entrypoint's superuser step requires an API token of exactly 40 hex characters.
if ! grep -qE '^[0-9a-f]{40}$' "$SECRET_DIR/api-token"; then
  say "api-token is not 40 hex characters; regenerating it (a bad value crash-loops the container)"
  python3 -c "import secrets; print(secrets.token_hex(20), end='')" > "$SECRET_DIR/api-token"
  chmod 600 "$SECRET_DIR/api-token"
fi

# ConfigMap/Secret changes do not restart a pod: the container's environment was resolved when it
# started. So compare what is in the cluster with what is on disk, and restart if the token moved --
# otherwise a corrected secret sits unused while the old container keeps failing.
current=$(kubectl -n "$NS" get secret nautobot-secrets -o jsonpath='{.data.api-token}' 2>/dev/null)
desired=$(base64 -w0 < "$SECRET_DIR/api-token")

kubectl create secret generic nautobot-secrets -n "$NS" \
  --from-file=db-password="$SECRET_DIR/db-password" \
  --from-file=secret-key="$SECRET_DIR/secret-key" \
  --from-file=admin-password="$SECRET_DIR/admin-password" \
  --from-file=api-token="$SECRET_DIR/api-token" \
  --dry-run=client -o yaml | kubectl apply -f - 2>&1 | sed 's/^/  /'
kubectl -n "$NS" get secret nautobot-secrets >/dev/null 2>&1 \
  && say "secret nautobot-secrets is present" \
  || { say "secret nautobot-secrets is MISSING -- pods will never start"; exit 1; }
if [ "$current" != "$desired" ]; then
  say "the API token changed in the cluster; restarting the deployment so the container picks it up"
  kubectl -n "$NS" rollout restart deploy/nautobot >/dev/null 2>&1
fi

say "waiting for Nautobot (migrations on first start; the entrypoint fails hard if check --deploy fails)"
kubectl -n "$NS" rollout status deploy/nautobot --timeout=900s 2>&1 | sed 's/^/  /'
ready=$(kubectl -n "$NS" get pods -l app=nautobot --field-selector=status.phase=Running \
  -o jsonpath='{.items[?(@.status.containerStatuses[0].ready==true)].metadata.name}' 2>/dev/null | awk '{print $1}')
kubectl -n "$NS" get pods -o wide | sed 's/^/  /'
[ -n "$ready" ] || { say "Nautobot is not ready; logs:"; kubectl -n "$NS" logs deploy/nautobot --tail=30 | sed 's/^/  /'; exit 1; }

if [ "${1:-}" = "--seed" ]; then
  say "seeding from inventory/fabric-a.yaml"
  # Re-select the pod here rather than reuse the one chosen before the rollout: with more than one
  # deploy running, or a rollover in flight, the earlier choice can be a pod that is already
  # terminating, and the exec then dies with "command terminated with exit code 137".
  pod=$(kubectl -n "$NS" get pods -l app=nautobot --field-selector=status.phase=Running \
    -o jsonpath='{.items[?(@.status.containerStatuses[0].ready==true)].metadata.name}' 2>/dev/null | awk '{print $1}')
  [ -n "$pod" ] || pod="$ready"
  python3 -c "import json,yaml; json.dump(yaml.safe_load(open('inventory/fabric-a.yaml')), open('/tmp/fabric-a.json','w'))"
  kubectl -n "$NS" cp /tmp/fabric-a.json "$pod:/tmp/fabric-a.json" -c nautobot >/dev/null
  kubectl -n "$NS" cp platform/nautobot/seed.py "$pod:/tmp/seed.py" -c nautobot >/dev/null
  kubectl -n "$NS" exec "$pod" -c nautobot -- nautobot-server shell -c "exec(open('/tmp/seed.py').read())" 2>&1 \
    | tee /tmp/nautobot-seed.out | sed 's/^/  /'
  # Stop here if the seed did not run. Continuing turns one clear failure ("the exec died") into a
  # cascade of confusing ones ("container not found") from the API check that follows it.
  seed_rc=${PIPESTATUS[0]}
  if [ "$seed_rc" -ne 0 ]; then
    say "the seed did not complete (exit $seed_rc): the fixture was not loaded, so there is nothing to read back"
    exit "$seed_rc"
  fi
  token=$(grep -oE '^TOKEN=[[:alnum:]_.#-]+' /tmp/nautobot-seed.out | tail -1 | cut -d= -f2)
  # printf, not echo: this value is the entrypoint's NAUTOBOT_SUPERUSER_API_TOKEN, which it
  # interpolates into a Python heredoc. A trailing newline from `echo` splits that heredoc and the
  # container dies on `SyntaxError: unterminated string literal`.
  if [ -n "$token" ]; then printf '%s' "$token" > "$SECRET_DIR/api-token"; chmod 600 "$SECRET_DIR/api-token"; say "API token stored in $SECRET_DIR/api-token"; fi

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
