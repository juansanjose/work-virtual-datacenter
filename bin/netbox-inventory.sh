#!/usr/bin/env bash
# Derive the fabric inventory from NetBox, the source of truth, and record the revision it came from.
#
# Writes:
#   artifacts/netbox/inventory.json   the inventory, in the same shape inventory/fabric-a.yaml has
#   artifacts/netbox/snapshot.json    what was read, when, the counts, and the snapshot revision
#
# The reader runs inside the NetBox container (the API is only reachable there) and prints one JSON
# document holding the inventory text and the hash of that text. This script writes the text verbatim
# and then checks the file's hash against the one the reader claimed, so the snapshot cannot describe
# an inventory that was not the one written.
#
#   bin/netbox-inventory.sh
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
NS=netbox
OUT=artifacts/netbox

say() { printf '  %s\n' "$*"; }

pod=$(kubectl -n "$NS" get pods -l app=netbox --field-selector=status.phase=Running \
  -o jsonpath='{.items[?(@.status.containerStatuses[0].ready==true)].metadata.name}' 2>/dev/null | awk '{print $1}')
[ -n "$pod" ] || { say "no ready NetBox pod; deploy it first (bin/deploy-netbox.sh --seed)"; exit 1; }

# A pod replacement loses /tmp/token.txt. Restore the persisted credential without printing it.
[ -s /srv/vdc/netbox/api-token ] || { say "missing persisted NetBox API token"; exit 1; }
kubectl -n "$NS" exec -i "$pod" -c netbox -- sh -c 'umask 077; cat > /tmp/token.txt' < /srv/vdc/netbox/api-token || exit 1
mkdir -p "$OUT"
tmp=$(mktemp)
kubectl -n "$NS" cp platform/netbox/to_inventory.py "$pod:/tmp/to_inventory.py" -c netbox >/dev/null || exit 1
if ! kubectl -n "$NS" exec "$pod" -c netbox -- /opt/netbox/venv/bin/python /tmp/to_inventory.py > "$tmp" 2>/tmp/netbox-inventory.err; then
  say "the reader refused to derive an inventory from NetBox:"
  sed 's/^/    /' /tmp/netbox-inventory.err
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

# Self-verification: the hash the reader reported must be the hash on disk.
got = hashlib.sha256(target.read_bytes()).hexdigest()
if got != doc["sha256"]:
    print(f"  FAIL  the written inventory hashes to {got[:16]}... but the reader reported "
          f"{doc['sha256'][:16]}...: the snapshot would describe a different inventory")
    sys.exit(1)
(doc["snapshot"])["written_path"] = str(target)

snap = out_dir / "snapshot.json"
snap.write_text(json.dumps(doc["snapshot"], indent=2, sort_keys=True) + "\n")
print(f"  wrote {target} ({len(text)} bytes, sha256 {got[:16]}...)")
print(f"  wrote {snap}")
print(f"  revision {doc['snapshot']['revision']}")
print(f"  read from NetBox: " + ", ".join(f"{k}={v}" for k, v in doc["snapshot"]["counts"].items()))
PY
rc=$?
rm -f "$tmp"
exit $rc
