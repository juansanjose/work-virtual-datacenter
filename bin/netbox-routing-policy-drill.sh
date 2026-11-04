#!/usr/bin/env bash
# Use case 1, authored in the source of truth: define a routing-policy change in NetBox, render it,
# review the artifact difference, apply it through the change engine, verify it at the peer, and put it
# back.
#
#   bin/netbox-routing-policy-drill.sh
#
# The change is what a device advertises. It is made in NetBox through the API (nothing edits a device
# or a file by hand), and the point is the chain that follows: NetBox -> derived inventory -> snapshot
# revision -> rendered artifact -> change file -> rollout with a canary -> the peer's BGP table.
#
# Cleanup is a trap, not a happy path: the drill puts the advertisement back even if it dies partway,
# so a failed run does not leave the fabric advertising something the source of truth does not say.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
PASS=0
FAIL=0
ADDED_PREFIX=10.1.0.0/30
VANILLA_PREFIX=10.0.0.1/32

pass() { printf '  PASS  %s\n' "$*"; PASS=$((PASS + 1)); }
fail() { printf '  FAIL  %s\n' "$*"; FAIL=$((FAIL + 1)); }
note() { printf '        %s\n' "$*"; }

netbox_pod() {
  kubectl -n netbox get pods -l app=netbox --field-selector=status.phase=Running \
    -o jsonpath='{.items[?(@.status.containerStatuses[0].ready==true)].metadata.name}' 2>/dev/null | awk '{print $1}'
}

netbox_author() {  # netbox_author <prefix>...
  local pod; pod=$(netbox_pod)
  kubectl -n netbox cp platform/netbox/set-advertise.py "$pod:/tmp/set-advertise.py" -c netbox >/dev/null
  kubectl -n netbox exec "$pod" -c netbox -- /opt/netbox/venv/bin/python /tmp/set-advertise.py s1 "$@"
}

peer_routes() {  # what s2 has learned from s1
  docker exec clab-netlab-s2 vtysh -c 'show ip bgp neighbors 10.1.0.1 routes' 2>/dev/null |
    grep -cE '^\s+\*?>?\s*\*?\s*10\.' || echo 0
}

peer_sees() { docker exec clab-netlab-s2 vtysh -c 'show ip bgp' 2>/dev/null | grep -q "$1"; }

revert() {
  netbox_author "$VANILLA_PREFIX" >/dev/null 2>&1 || true
  ./bin/netbox-inventory.sh >/dev/null 2>&1 || true
  make render-from-netbox >/dev/null 2>&1 || true
}
trap revert EXIT

echo "== 0. the starting state =="
note "s2's BGP table, before:"
docker exec clab-netlab-s2 vtysh -c 'show ip bgp' 2>/dev/null | grep -E '^BGP table|^\s+\*|Network' | head -5 | sed 's/^/          /'
./bin/vdc drift check >/dev/null 2>&1 && pass "the fabric starts clean (drift check exit 0)" \
  || fail "the fabric does not start clean; the drill would be measuring the wrong thing"

echo "== 1. the change is authored in NetBox, through the API =="
if netbox_author "$VANILLA_PREFIX" "$ADDED_PREFIX" >/dev/null 2>&1; then
  pass "NetBox now says s1 advertises $VANILLA_PREFIX and $ADDED_PREFIX"
else
  fail "could not author the change in NetBox"
fi

echo "== 2. the source of truth yields a new revision =="
if ./bin/netbox-inventory.sh > /tmp/rp-inventory.log 2>&1; then
  pass "a new inventory snapshot was taken"
  note "$(grep -E '^  revision' /tmp/rp-inventory.log | sed 's/^  //')"
  python3 - <<'PY' && pass "the derived inventory carries the new advertisement" || fail "the advertisement did not reach the inventory"
import json, sys
inv = json.load(open("artifacts/netbox/inventory.json"))
s1 = next(n for n in inv["nodes"] if n["name"] == "s1")
sys.exit(0 if "10.1.0.0/30" in s1["advertise"] else 1)
PY
else
  fail "the reader refused to derive an inventory"; sed 's/^/        /' /tmp/rp-inventory.log
fi

echo "== 3. rendering shows the change as a reviewable difference =="
make render-from-netbox > /tmp/rp-render.log 2>&1 || fail "the renderer refused the NetBox inventory"
if grep -q "$ADDED_PREFIX" artifacts/netbox-render/fabric-a/s1.conf 2>/dev/null; then
  pass "the rendered artifact for s1 carries $ADDED_PREFIX"
  note "$(grep -nE "network .*$ADDED_PREFIX" artifacts/netbox-render/fabric-a/s1.conf | head -2 | sed 's/^/          /')"
else
  fail "the rendered artifact does not carry the change"
fi

echo "== 4. a change file is generated from the artifact manifest =="
if ./bin/vdc change-from-artifact --manifest artifacts/netbox-render/fabric-a/manifest.json \
     --out changes/rendered-netbox-policy.yaml > /tmp/rp-change.log 2>&1; then
  pass "the engine generated a change from the rendered bytes"
  sed 's/^/        /' /tmp/rp-change.log
else
  fail "the change could not be generated from the manifest"
  sed 's/^/        /' /tmp/rp-change.log
fi

echo "== 5. the rollout applies it, canary first =="
if ./bin/vdc rollout --change changes/rendered-netbox-policy.yaml > /tmp/rp-rollout.log 2>&1; then
  pass "the rollout completed"
  grep -E "canary|staged|complete" /tmp/rp-rollout.log | head -6 | sed 's/^/        /'
else
  fail "the rollout failed"
  tail -6 /tmp/rp-rollout.log | sed 's/^/        /'
fi

echo "== 6. the peer sees it: the datapath, not the control plane =="
if peer_sees "$ADDED_PREFIX"; then
  pass "s2's BGP table contains $ADDED_PREFIX"
  docker exec clab-netlab-s2 vtysh -c 'show ip bgp' 2>/dev/null | grep -E "$ADDED_PREFIX" | head -3 | sed 's/^/        /'
else
  fail "s2 does not have $ADDED_PREFIX; the change did not reach the fabric"
fi
./bin/vdc drift check >/dev/null 2>&1 && pass "the fabric now matches the intended state rendered from NetBox" \
  || fail "drift remains after the rollout"

echo "== 7. reverting the source of truth takes the change back out =="
netbox_author "$VANILLA_PREFIX" >/dev/null 2>&1
./bin/netbox-inventory.sh > /tmp/rp-inventory2.log 2>&1
make render-from-netbox > /tmp/rp-render2.log 2>&1
./bin/vdc change-from-artifact --manifest artifacts/netbox-render/fabric-a/manifest.json \
  --out changes/rendered-netbox-policy-revert.yaml > /tmp/rp-change2.log 2>&1
if ./bin/vdc rollout --change changes/rendered-netbox-policy-revert.yaml > /tmp/rp-rollout2.log 2>&1; then
  pass "the revert rollout completed"
else
  fail "the revert rollout failed"; tail -6 /tmp/rp-rollout2.log | sed 's/^/        /'
fi
if peer_sees "$ADDED_PREFIX"; then
  fail "s2 still has $ADDED_PREFIX after the revert: the change is additive only"
else
  pass "s2 no longer has $ADDED_PREFIX: the engine converges in both directions"
fi
./bin/vdc drift check >/dev/null 2>&1 && pass "the fabric is clean again" || fail "drift remains after the revert"

echo
echo "netbox routing-policy drill: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ] || exit 1
