#!/usr/bin/env bash
# Prove that NetBox can drive the change engine: derive the inventory from it, render from that, and
# show the result is the same artifact the committed fixture produces -- and that it *follows NetBox*
# when NetBox changes.
#
#   bin/verify-netbox-source.sh
#
# The last check is the one that matters. "The two sources agree" can be true for a reader that ignores
# NetBox entirely and echoes the fixture, so the drill changes a value in NetBox, requires the derived
# inventory and the rendered artifact to change with it, then puts it back and requires them to agree
# again. A fault injection without a positive control is a check that cannot fail.
#
# No device is touched at any point: the change is made in NetBox and the drill asserts the running
# configurations are byte-identical afterwards.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
NS=netbox
PASS=0
FAIL=0
DRILL_DESC="netbox-source-drill"
ORIGINAL_TMP=$(mktemp)

pass() { printf '  PASS  %s\n' "$*"; PASS=$((PASS + 1)); }
fail() { printf '  FAIL  %s\n' "$*"; FAIL=$((FAIL + 1)); }
note() { printf '        %s\n' "$*"; }

netbox_pod() {
  kubectl -n "$NS" get pods -l app=netbox --field-selector=status.phase=Running \
    -o jsonpath='{.items[?(@.status.containerStatuses[0].ready==true)].metadata.name}' 2>/dev/null | awk '{print $1}'
}

api() {  # api <script> [args...] -- run a helper inside the NetBox container
  local script="$1"; shift
  local pod; pod=$(netbox_pod)
  kubectl -n "$NS" cp "platform/netbox/$script" "$pod:/tmp/$script" -c netbox >/dev/null
  kubectl -n "$NS" exec "$pod" -c netbox -- /opt/netbox/venv/bin/python "/tmp/$script" "$@"
}

running_config_hashes() {
  for node in s1 s2; do
    docker exec "clab-netlab-$node" vtysh -c 'show running-config' 2>/dev/null | sha256sum | cut -c1-16
  done
}

# Revert the drill's change even if the script dies: leaving a sentinel description in the source of
# truth would contaminate the next run (and every later reader).
cleanup() {
  api drill-set-description.py s1 Ethernet0 "s1 -> s2 [external]" >/dev/null 2>&1 || true
  rm -f "$ORIGINAL_TMP"
}
trap cleanup EXIT

before_hashes=$(running_config_hashes)

echo "== 1. the source of truth yields an inventory, and the snapshot matches it =="
if ./bin/netbox-inventory.sh > /tmp/netbox-inventory-drill.log 2>&1; then
  pass "the reader derived an inventory from NetBox"
  note "$(grep -E '^  revision' /tmp/netbox-inventory-drill.log | sed 's/^  //')"
else
  fail "the reader refused to derive an inventory"
  sed 's/^/        /' /tmp/netbox-inventory-drill.log
  exit 1  # Never verify stale snapshots after a failed read.
fi

echo "== 2. the derived inventory is the fixture =="
python3 - <<'PY' && pass "the derived inventory equals inventory/fabric-a.yaml, field for field" || fail "the derived inventory differs from the fixture"
import json, sys, yaml
derived = json.load(open("artifacts/netbox/inventory.json"))
fixture = yaml.safe_load(open("inventory/fabric-a.yaml"))

def walk(a, b, path=""):
    out = []
    if isinstance(a, dict) and isinstance(b, dict):
        for k in sorted(set(a) | set(b)):
            out += walk(a.get(k, "<missing>"), b.get(k, "<missing>"), f"{path}.{k}")
    elif isinstance(a, list) and isinstance(b, list):
        if len(a) != len(b):
            out.append(f"{path}: {len(a)} vs {len(b)} entries")
        for i, (x, y) in enumerate(zip(a, b)):
            out += walk(x, y, f"{path}[{i}]")
    elif a != b:
        out.append(f"{path}: fixture={a!r} derived={b!r}")
    return out

diffs = walk(fixture, derived)
for line in diffs[:10]:
    print(f"        {line}")
print(f"        {len(diffs)} difference(s)")
sys.exit(1 if diffs else 0)
PY

echo "== 3. rendering from NetBox is byte-identical to the committed artifacts =="
rm -rf /tmp/netbox-render
if /root/.venvs/netlab/bin/python network/ansible/render.py --inventory artifacts/netbox/inventory.json \
     --out /tmp/netbox-render > /tmp/netbox-render.log 2>&1; then
  if python3 - <<'PY'
import hashlib, json, pathlib, sys
manifest = json.load(open("artifacts/fabric-a/manifest.json"))
same = True
for artifact in manifest["artifacts"]:
    path = pathlib.Path(f"/tmp/netbox-render/{artifact['path']}")
    if not path.exists():
        print(f"        {artifact['device']}: missing from the NetBox render"); same = False; continue
    got = hashlib.sha256(path.read_bytes()).hexdigest()
    print(f"        {artifact['device']}: {'identical' if got == artifact['sha256'] else 'DIFFERENT'} to the committed artifact")
    same = same and got == artifact["sha256"]
sys.exit(0 if same else 1)
PY
  then
    pass "every artifact rendered from NetBox matches the committed one"
  else
    fail "an artifact rendered from NetBox differs from the committed one"
  fi
else
  fail "the renderer refused the NetBox-derived inventory"
  tail -5 /tmp/netbox-render.log | sed 's/^/        /'
fi

echo "== 4. positive control: change NetBox, and the artifact must follow =="
api drill-set-description.py s1 Ethernet0 "$DRILL_DESC" >/dev/null 2>&1 \
  && note "changed s1:Ethernet0's description in NetBox" \
  || fail "could not change the description in NetBox (the drill proves nothing without it)"
if ./bin/netbox-inventory.sh > /tmp/netbox-inventory-drill2.log 2>&1; then
  if grep -q "$DRILL_DESC" artifacts/netbox/inventory.json; then
    pass "the change in NetBox reached the derived inventory"
  else
    fail "the change in NetBox did NOT reach the derived inventory: the reader may not be reading NetBox"
  fi
  rm -rf /tmp/netbox-render2
  /root/.venvs/netlab/bin/python network/ansible/render.py --inventory artifacts/netbox/inventory.json \
    --out /tmp/netbox-render2 >/dev/null 2>&1
  if grep -q "$DRILL_DESC" /tmp/netbox-render2/fabric-a/s1.conf 2>/dev/null; then
    pass "the change reached the rendered artifact"
  else
    fail "the change did not reach the rendered artifact"
  fi
else
  fail "the reader failed after the change"
fi

echo "== 5. the fabric itself was never touched =="
after_hashes=$(running_config_hashes)
if [ "$before_hashes" = "$after_hashes" ]; then
  pass "both devices' running configurations are unchanged: this drill edits the inventory, not the fabric"
else
  fail "a device's running configuration changed during an inventory-only drill"
fi

echo "== 6. putting NetBox back restores agreement =="
api drill-set-description.py s1 Ethernet0 "s1 -> s2 [external]" >/dev/null 2>&1
./bin/netbox-inventory.sh >/dev/null 2>&1
if python3 - <<'PY'
import json, sys, yaml
derived = json.load(open("artifacts/netbox/inventory.json"))
fixture = yaml.safe_load(open("inventory/fabric-a.yaml"))
sys.exit(0 if derived == fixture else 1)
PY
then
  pass "the derived inventory equals the fixture again"
else
  fail "the derived inventory still differs after the revert"
fi
if ./bin/vdc drift check >/dev/null 2>&1; then
  pass "the fabric still matches its intended state (drift check exit 0)"
else
  fail "the fabric drifted during the drill"
fi

echo
echo "netbox as source of truth: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ] || exit 1
