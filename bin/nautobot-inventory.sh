#!/usr/bin/env bash
# Derive the fabric inventory from Nautobot, the second inventory profile, for comparison with the
# NetBox one.
#
# Writes artifacts/nautobot/{inventory.json,snapshot.json} with the same contract as its NetBox twin:
# the inventory verbatim, plus the snapshot (counts, newest object change, revision, and the hash the
# reader reported). The written file is re-hashed against that claim, so a snapshot cannot describe an
# inventory that was not the one written.
#
#   bin/nautobot-inventory.sh
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
NS=nautobot
OUT=artifacts/nautobot

say() { printf '  %s\n' "$*"; }

pod=$(kubectl -n "$NS" get pods -l app=nautobot --field-selector=status.phase=Running \
  -o jsonpath='{.items[?(@.status.containerStatuses[0].ready==true)].metadata.name}' 2>/dev/null | awk '{print $1}')
[ -n "$pod" ] || { say "no ready Nautobot pod; deploy it first (bin/deploy-nautobot.sh --seed)"; exit 1; }

[ -s /srv/vdc/nautobot/api-token ] || { say "missing persisted Nautobot API token"; exit 1; }
kubectl -n "$NS" exec -i "$pod" -c nautobot -- sh -c 'umask 077; cat > /tmp/token.txt' < /srv/vdc/nautobot/api-token || exit 1
mkdir -p "$OUT"
tmp=$(mktemp)
kubectl -n "$NS" cp platform/nautobot/to_inventory.py "$pod:/tmp/to_inventory.py" -c nautobot >/dev/null || exit 1
if ! kubectl -n "$NS" exec "$pod" -c nautobot -- python /tmp/to_inventory.py > "$tmp" 2>/tmp/nautobot-inventory.err; then
  say "the reader refused to derive an inventory from Nautobot:"
  sed 's/^/    /' /tmp/nautobot-inventory.err
  rm -f "$tmp"
  exit 1
fi

python3 - "$tmp" "$OUT" <<'PY'
import hashlib
import json
import pathlib
import sys

raw, out_dir = sys.argv[1], pathlib.Path(sys.argv[2])
doc = json.load(open(raw))
text = doc["inventory_text"]
target = out_dir / "inventory.json"
target.write_text(text)

got = hashlib.sha256(target.read_bytes()).hexdigest()
if got != doc["sha256"]:
    print(f"  FAIL  the written inventory hashes to {got[:16]}... but the reader reported "
          f"{doc['sha256'][:16]}...: the snapshot would describe a different inventory")
    sys.exit(1)
doc["snapshot"]["written_path"] = str(target)

snap = out_dir / "snapshot.json"
snap.write_text(json.dumps(doc["snapshot"], indent=2, sort_keys=True) + "\n")
print(f"  wrote {target} ({len(text)} bytes, sha256 {got[:16]}...)")
print(f"  wrote {snap}")
print(f"  revision {doc['snapshot']['revision']}")
print("  read from Nautobot: " + ", ".join(f"{k}={v}" for k, v in doc["snapshot"]["counts"].items()))
PY
rc=$?
rm -f "$tmp"
exit $rc
