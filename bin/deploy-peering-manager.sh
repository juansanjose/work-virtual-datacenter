#!/usr/bin/env bash
# Deploy Peering Manager into the adopted cluster, on Proxmox-backed storage.
#
# The third profile: routing policy and peer data, kept separate from the device inventory by design.
#
#   bin/deploy-peering-manager.sh
#
# The image is configured by a configuration.py module rather than by environment variables, so this
# script renders one from platform/peering-manager/configuration.py.tmpl with the database password and
# secret key substituted from files on the Proxmox pool, and keeps the rendered file in a Secret (it
# holds both). Nothing secret is written into the repository.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
NS=peering-manager
SECRET_DIR=/srv/vdc/peering-manager
TMPL=platform/peering-manager/configuration.py.tmpl

say() { printf '  %s\n' "$*"; }

# One deploy at a time: two runs race for the same Secret and the same pod (see the other profiles).
mkdir -p "$SECRET_DIR" 2>/dev/null && chmod 700 "$SECRET_DIR" 2>/dev/null
LOCK="$SECRET_DIR/deploy.lock"
if ! mkdir "$LOCK" 2>/dev/null; then
  say "another deploy-peering-manager.sh is already running (lock held: $LOCK)"
  exit 1
fi
trap 'rmdir "$LOCK" 2>/dev/null' EXIT

say "manifests (the namespace must exist before anything is created inside it)"
kubectl apply -f platform/peering-manager/manifests.yaml 2>&1 | sed 's/^/  /'

say "secrets (generated once, never in git: $SECRET_DIR)"
for pair in "db-password:DB_PASSWORD" "secret-key:SECRET_KEY" "admin-password:SUPERUSER_PASSWORD" "api-token:SUPERUSER_API_TOKEN"; do
  key="${pair%%:*}"; file="$SECRET_DIR/$key"
  if [ ! -s "$file" ]; then
    case "$key" in
      admin-password) head -c 18 /dev/urandom | base64 | tr -d '/+=' | head -c 20 > "$file" ;;
      # Django refuses to start with a short SECRET_KEY; 64 base64 characters is comfortably past it.
      secret-key)     head -c 64 /dev/urandom | base64 | tr -d '\n' > "$file" ;;
      # The entrypoint builds a Token with this value, and the API expects 40 hex characters.
      api-token)      python3 -c "import secrets; print(secrets.token_hex(20), end='')" > "$file" ;;
      *)              head -c 48 /dev/urandom | base64 | tr -d '\n' > "$file" ;;
    esac
    chmod 600 "$file"
    say "generated $file"
  else
    say "$file already exists, left alone"
  fi
done

# Normalise: a trailing newline in a value that gets interpolated into a generated file is a trap (it
# is what crash-looped the Nautobot container, whose entrypoint interpolates its token into a heredoc).
for file in "$SECRET_DIR"/db-password "$SECRET_DIR"/secret-key "$SECRET_DIR"/admin-password "$SECRET_DIR"/api-token; do
  [ -s "$file" ] || continue
  printf '%s' "$(tr -d '[:space:]' < "$file")" > "$file"
done
if ! grep -qE '^[0-9a-f]{40}$' "$SECRET_DIR/api-token"; then
  say "api-token is not 40 hex characters; regenerating it"
  python3 -c "import secrets; print(secrets.token_hex(20), end='')" > "$SECRET_DIR/api-token"
  chmod 600 "$SECRET_DIR/api-token"
fi

say "rendering configuration.py from $TMPL"
python3 - "$TMPL" "$SECRET_DIR" <<'PY'
import pathlib, sys
tmpl, secret_dir = pathlib.Path(sys.argv[1]), pathlib.Path(sys.argv[2])
text = tmpl.read_text()
for placeholder, key in (("@@DB_PASSWORD@@", "db-password"), ("@@SECRET_KEY@@", "secret-key")):
    text = text.replace(placeholder, (secret_dir / key).read_text().strip())
# The database and cache are Services in this namespace.
text = text.replace("@@DB_HOST@@", "postgres").replace("@@REDIS_HOST@@", "redis")
# Check the placeholders by name, not by looking for "@@" anywhere: the template's own comment explains
# the placeholder syntax, and a naive search finds that comment and fails a perfectly good render.
leftover = [p for p in ("@@DB_PASSWORD@@", "@@SECRET_KEY@@", "@@DB_HOST@@", "@@REDIS_HOST@@") if p in text]
if leftover:
    raise SystemExit(f"unsubstituted placeholder(s) left in configuration.py: {', '.join(leftover)}")
out = secret_dir / "configuration.py"
out.write_text(text)
out.chmod(0o600)
print(f"  wrote {out} ({len(text)} bytes)")
PY

current=$(kubectl -n "$NS" get secret peering-manager-config -o jsonpath='{.data.configuration\.py}' 2>/dev/null)
desired=$(base64 -w0 < "$SECRET_DIR/configuration.py")

kubectl -n "$NS" create secret generic peering-manager-config \
  --from-file=db-password="$SECRET_DIR/db-password" \
  --from-file=configuration.py="$SECRET_DIR/configuration.py" \
  --from-file=admin-password="$SECRET_DIR/admin-password" \
  --from-file=api-token="$SECRET_DIR/api-token" \
  --dry-run=client -o yaml | kubectl apply -f - 2>&1 | sed 's/^/  /'
kubectl -n "$NS" get secret peering-manager-config >/dev/null 2>&1 \
  && say "secret peering-manager-config is present" \
  || { say "secret peering-manager-config is MISSING -- pods will never start"; exit 1; }
if [ "$current" != "$desired" ]; then
  say "the configuration changed in the cluster; restarting the deployment so the container picks it up"
  kubectl -n "$NS" rollout restart deploy/peering-manager >/dev/null 2>&1
fi

say "waiting for Peering Manager (it migrates on start, then creates the superuser)"
kubectl -n "$NS" rollout status deploy/peering-manager --timeout=900s 2>&1 | sed 's/^/  /'
ready=$(kubectl -n "$NS" get pods -l app=peering-manager --field-selector=status.phase=Running \
  -o jsonpath='{.items[?(@.status.containerStatuses[0].ready==true)].metadata.name}' 2>/dev/null | awk '{print $1}')
kubectl -n "$NS" get pods -o wide | sed 's/^/  /'
[ -n "$ready" ] || { say "Peering Manager is not ready; logs:"; kubectl -n "$NS" logs deploy/peering-manager --tail=30 | sed 's/^/  /'; exit 1; }

if [ "${1:-}" = "--seed" ]; then
  say "seeding from inventory/fabric-a.yaml"
  # Re-select the pod: a rollover during this run would leave the earlier choice terminating.
  pod=$(kubectl -n "$NS" get pods -l app=peering-manager --field-selector=status.phase=Running \
    -o jsonpath='{.items[?(@.status.containerStatuses[0].ready==true)].metadata.name}' 2>/dev/null | awk '{print $1}')
  [ -n "$pod" ] || pod="$ready"
  python3 -c "import json,yaml; json.dump(yaml.safe_load(open('inventory/fabric-a.yaml')), open('/tmp/fabric-a.json','w'))"
  kubectl -n "$NS" cp /tmp/fabric-a.json "$pod:/tmp/fabric-a.json" -c peering-manager >/dev/null
  kubectl -n "$NS" cp platform/peering-manager/seed.py "$pod:/tmp/seed.py" -c peering-manager >/dev/null
  kubectl -n "$NS" exec "$pod" -c peering-manager -- /opt/peering-manager/venv/bin/python \
    /opt/peering-manager/manage.py shell -c "exec(open('/tmp/seed.py').read())" 2>&1 \
    | tee /tmp/peering-manager-seed.out | sed 's/^/  /'
  seed_rc=${PIPESTATUS[0]}
  if [ "$seed_rc" -ne 0 ]; then
    say "the seed did not complete (exit $seed_rc): the peering was not loaded"
    exit "$seed_rc"
  fi

  say "reading the peering back through the API"
  kubectl -n "$NS" cp platform/peering-manager/verify-api.py "$pod:/tmp/verify-api.py" -c peering-manager >/dev/null
  # Passed as an environment variable rather than written to a file, so the token does not linger in
  # the container's filesystem after the check.
  kubectl -n "$NS" exec "$pod" -c peering-manager -- env TOKEN="$(cat "$SECRET_DIR/api-token")" \
    /opt/peering-manager/venv/bin/python /tmp/verify-api.py 2>&1 | sed 's/^/  /'
  api_rc=${PIPESTATUS[0]}
fi

say "where the data lives"
kubectl -n "$NS" get pvc | sed 's/^/  /'
ls -d /srv/k8s/peering-manager-* 2>/dev/null | sed 's/^/  pool: /'
say "reach it: kubectl -n $NS port-forward svc/peering-manager 8002:80   (admin password: $SECRET_DIR/admin-password)"
# With --seed the script exits with the API check's status.
exit "${api_rc:-0}"
