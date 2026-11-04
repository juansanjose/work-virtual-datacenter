#!/usr/bin/env bash
# Compare the two inventory profiles: NetBox and Nautobot, both seeded from the same fixture.
#
#   bin/verify-inventory-agreement.sh
#
# The point of the check is not that they agree today (two seedings of one file would be expected to),
# it is that the comparison *can* fail: the drill changes a value in one profile only and requires the
# two to disagree, then puts it back and requires agreement again. A comparison that cannot fail is
# not a comparison.
#
# Neither profile is authoritative in this check. Where they disagree, that is the finding.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
PASS=0
FAIL=0
DRILL_DESC="agreement-drill"

pass() { printf '  PASS  %s\n' "$*"; PASS=$((PASS + 1)); }
fail() { printf '  FAIL  %s\n' "$*"; FAIL=$((FAIL + 1)); }
note() { printf '        %s\n' "$*"; }

nautobot_pod() {
  kubectl -n nautobot get pods -l app=nautobot --field-selector=status.phase=Running \
    -o jsonpath='{.items[?(@.status.containerStatuses[0].ready==true)].metadata.name}' 2>/dev/null | awk '{print $1}'
}

nautobot_drill() {  # nautobot_drill <device> <interface> <description>
  local pod; pod=$(nautobot_pod)
  kubectl -n nautobot cp platform/nautobot/drill-set-description.py "$pod:/tmp/drill.py" -c nautobot >/dev/null
  kubectl -n nautobot exec "$pod" -c nautobot -- python /tmp/drill.py "$@"
}

running_config_hashes() {
  for node in s1 s2; do
    docker exec "clab-netlab-$node" vtysh -c 'show running-config' 2>/dev/null | sha256sum | cut -c1-16
  done
}

cleanup() { nautobot_drill s1 Ethernet0 "s1 -> s2 [external]" >/dev/null 2>&1 || true; }
trap cleanup EXIT

before_hashes=$(running_config_hashes)

echo "== 1. both profiles yield an inventory =="
if ./bin/netbox-inventory.sh > /tmp/agree-netbox.log 2>&1; then
  pass "NetBox derived an inventory"
  note "$(grep -E '^  revision' /tmp/agree-netbox.log | sed 's/^  //')"
else
  fail "NetBox refused to derive an inventory"; sed 's/^/        /' /tmp/agree-netbox.log
fi
if ./bin/nautobot-inventory.sh > /tmp/agree-nautobot.log 2>&1; then
  pass "Nautobot derived an inventory"
  note "$(grep -E '^  revision' /tmp/agree-nautobot.log | sed 's/^  //')"
else
  fail "Nautobot refused to derive an inventory"; sed 's/^/        /' /tmp/agree-nautobot.log
fi

echo "== 2. the two inventories are the same statement =="
python3 - <<'PY' && pass "the two profiles describe the same fabric, field for field" || fail "the two profiles disagree"
import json, sys
nb = json.load(open("artifacts/netbox/inventory.json"))
nbu = json.load(open("artifacts/nautobot/inventory.json"))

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
        out.append(f"{path}: netbox={a!r} nautobot={b!r}")
    return out

diffs = walk(nb, nbu)
for line in diffs[:12]:
    print(f"        {line}")
print(f"        {len(diffs)} difference(s)" if diffs else "        0 difference(s)")
sys.exit(1 if diffs else 0)
PY

echo "== 3. both render to the same artifacts, and to the committed ones =="
rm -rf /tmp/agree-netbox-render /tmp/agree-nautobot-render
for profile in netbox nautobot; do
  out="/tmp/agree-$profile-render"
  /root/.venvs/netlab/bin/python network/ansible/render.py --inventory "artifacts/$profile/inventory.json" \
    --out "$out" >/dev/null 2>&1 || fail "the renderer refused the $profile inventory"
done
python3 - <<'PY' && pass "both profiles render the committed artifact hashes" || fail "a profile renders something else"
import hashlib, json, pathlib, sys
manifest = json.load(open("artifacts/fabric-a/manifest.json"))
ok = True
for profile in ("netbox", "nautobot"):
    for artifact in manifest["artifacts"]:
        path = pathlib.Path(f"/tmp/agree-{profile}-render/{artifact['path']}")
        got = hashlib.sha256(path.read_bytes()).hexdigest() if path.exists() else None
        agree = got == artifact["sha256"]
        print(f"        {profile:8s} {artifact['device']}: {'same' if agree else 'DIFFERENT'}")
        ok = ok and agree
sys.exit(0 if ok else 1)
PY

echo "== 4. positive control: make one profile disagree =="
if nautobot_drill s1 Ethernet0 "$DRILL_DESC" >/dev/null 2>&1; then
  note "changed s1:Ethernet0's description in Nautobot only"
  ./bin/nautobot-inventory.sh >/dev/null 2>&1
  ./bin/netbox-inventory.sh >/dev/null 2>&1
  if python3 - <<'PY'
import json, sys
nb = json.load(open("artifacts/netbox/inventory.json"))
nbu = json.load(open("artifacts/nautobot/inventory.json"))
sys.exit(0 if nb != nbu else 1)
PY
  then
    pass "the comparison noticed: NetBox and Nautobot now disagree"
    if python3 - <<'PY'
import json, sys
nbu = json.load(open("artifacts/nautobot/inventory.json"))
desc = nbu["nodes"][0]["interfaces"][0]["description"]
sys.exit(0 if desc == "agreement-drill" else 1)
PY
    then
      pass "the disagreement is the change that was made, not noise"
    else
      fail "they disagree, but not about the value that was changed"
    fi
  else
    fail "the profiles still agree after one of them was changed: this check cannot fail"
  fi
else
  fail "could not change Nautobot for the control"
fi

echo "== 5. the fabric itself was never touched =="
after_hashes=$(running_config_hashes)
if [ "$before_hashes" = "$after_hashes" ]; then
  pass "both devices' running configurations are unchanged: this drill compares inventories"
else
  fail "a device's running configuration changed during an inventory-only drill"
fi

echo "== 6. putting it back restores agreement =="
nautobot_drill s1 Ethernet0 "s1 -> s2 [external]" >/dev/null 2>&1
./bin/nautobot-inventory.sh >/dev/null 2>&1
./bin/netbox-inventory.sh >/dev/null 2>&1
if python3 - <<'PY'
import json, sys
sys.exit(0 if json.load(open("artifacts/netbox/inventory.json")) ==
             json.load(open("artifacts/nautobot/inventory.json")) else 1)
PY
then
  pass "the two profiles agree again"
else
  fail "they still disagree after the revert"
fi
./bin/vdc drift check >/dev/null 2>&1 && pass "the fabric still matches its intended state" \
  || fail "the fabric drifted during the drill"

echo
echo "inventory agreement: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ] || exit 1
