#!/usr/bin/env bash
# Phase 5 acceptance: a Redfish request visibly changes the correct guest, and the endpoint does not lie.
#
#   tests/acceptance/virtual-baremetal/redfish.sh
#
# The claims under test come from the plan: authenticated inventory, power on/off, boot selection against a
# real KubeVirt guest, and identity preserved across a restart of the adapter. A fourth claim is this
# project's own, after the ksushy evaluation: a power action that did not take effect must never answer 200.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
cd "$REPO"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
NS=virtual-baremetal
GUEST=bm-01
URL=http://127.0.0.1:9100/redfish/v1
CREDS=/srv/vdc/virtual-baremetal/redfish-credentials
PASS=0
FAIL=0
pass() { PASS=$((PASS + 1)); printf '  PASS  %s\n' "$*"; }
fail() { FAIL=$((FAIL + 1)); printf '  FAIL  %s\n' "$*"; }
say()  { printf '  %s\n' "$*"; }

[ -s "$CREDS" ] || { echo "no credentials at $CREDS"; exit 1; }
user=$(sed -n 1p "$CREDS"); pw=$(sed -n 2p "$CREDS")
get()  { curl -s -u "$user:$pw" "$URL$1"; }
code() { curl -s -o /dev/null -w '%{http_code}' -u "$user:$pw" "$@"; }
power() { get "/Systems/$GUEST" | python3 -c "import json,sys; print(json.load(sys.stdin)['PowerState'])" 2>/dev/null; }
uuid()  { get "/Systems/$GUEST" | python3 -c "import json,sys; print(json.load(sys.stdin)['UUID'])" 2>/dev/null; }
vmi_phase() { kubectl -n "$NS" get vmi "$GUEST" -o jsonpath='{.status.phase}' 2>/dev/null; }

trap 'kubectl -n "$NS" patch vm "$GUEST" --type=merge -p "{\"spec\":{\"runStrategy\":\"Manual\"}}" >/dev/null 2>&1' EXIT

printf '\n== 0. the endpoint is up and authenticates ==\n'
systemctl is-active vdc-redfish.service | grep -qx active && pass "vdc-redfish.service is running" \
  || { fail "vdc-redfish.service is not running"; exit 1; }
c=$(curl -s -o /dev/null -w '%{http_code}' "$URL/Systems/$GUEST")
[ "$c" = "401" ] && pass "without credentials: 401" || fail "without credentials: $c, want 401"
[ "$(code "$URL/Systems/$GUEST")" = "200" ] && pass "with credentials: 200" || fail "with credentials: $(code "$URL/Systems/$GUEST")"

printf '\n== 1. inventory comes from the guest, not from a cache ==\n'
before_power=$(power); before_uuid=$(uuid)
[ -n "$before_uuid" ] && pass "the system reports a UUID ($before_uuid)" || fail "no UUID in the inventory"
[ "$(get "/Systems/$GUEST" | python3 -c "import json,sys; d=json.load(sys.stdin); print(d['Id'])" 2>/dev/null)" = "$GUEST" ] \
  && pass "the system is $GUEST by name" || fail "the system does not identify as $GUEST"
say "  current PowerState: $before_power"

printf '\n== 2. a Redfish power-on changes the guest ==\n'
body=$(curl -s -u "$user:$pw" -X POST -H 'Content-Type: application/json' \
  -d '{"ResetType":"On"}' "$URL/Systems/$GUEST/Actions/ComputerSystem.Reset")
echo "$body" | python3 -c "import json,sys; d=json.load(sys.stdin); print('  response:', json.dumps({k: d.get(k) for k in ('Id','PowerState','Status')}))" 2>/dev/null
reported=$(printf '%s' "$body" | python3 -c "import json,sys; print(json.load(sys.stdin).get('PowerState'))" 2>/dev/null)
[ "$reported" = "On" ] && pass "the response reports PowerState On" || fail "the response reports ${reported:-nothing}"
[ "$(power)" = "On" ] && pass "an immediate re-read also reports On" || fail "re-read reports $(power)"
ok=0
for i in $(seq 1 30); do [ "$(vmi_phase)" = "Running" ] && { ok=1; break; }; sleep 3; done
[ "$ok" = 1 ] && pass "KubeVirt agrees: the VMI is Running" \
  || fail "the VMI never reached Running (phase $(vmi_phase)): the Redfish answer was not true"
say "  VMI on node $(kubectl -n "$NS" get vmi "$GUEST" -o jsonpath='{.status.nodeName}' 2>/dev/null)"

printf '\n== 3. boot selection ==\n'
[ "$(code -X PATCH -H 'Content-Type: application/json' \
     -d '{"Boot":{"BootSourceOverrideEnabled":"Once","BootSourceOverrideTarget":"Hdd"}}' \
     "$URL/Systems/$GUEST")" = "200" ] && pass "a boot override to Hdd is accepted" || fail "Hdd override rejected"
target=$(get "/Systems/$GUEST" | python3 -c "import json,sys; print(json.load(sys.stdin)['Boot']['BootSourceOverrideTarget'])" 2>/dev/null)
[ "$target" = "Hdd" ] && pass "the override is reported back ($target, Once)" || fail "override reads back as $target"
c=$(code -X PATCH -H 'Content-Type: application/json' \
      -d '{"Boot":{"BootSourceOverrideEnabled":"Once","BootSourceOverrideTarget":"Pxe"}}' "$URL/Systems/$GUEST")
[ "$c" = "501" ] && pass "PXE is refused with 501 rather than silently accepted" || fail "PXE override returned $c, want 501"
get "/Systems/$GUEST" >/dev/null 2>&1

printf '\n== 4. actions this adapter does not implement say so ==\n'
[ "$(code "$URL/Systems/$GUEST/BIOS")" = "501" ] && pass "BIOS settings: 501" || fail "BIOS returned $(code "$URL/Systems/$GUEST/BIOS")"
[ "$(code -X POST -H 'Content-Type: application/json' -d '{}' \
     "$URL/Managers/$GUEST/VirtualMedia/Cd/Actions/VirtualMedia.InsertMedia")" = "501" ] \
  && pass "virtual media insert: 501" || fail "virtual media was not refused"

printf '\n== 5. identity survives a restart of the adapter ==\n'
systemctl restart vdc-redfish.service
sleep 4
systemctl is-active vdc-redfish.service | grep -qx active || fail "the adapter did not come back"
after_uuid=$(uuid)
[ "$after_uuid" = "$before_uuid" ] && pass "the UUID is unchanged after a restart ($after_uuid)" \
  || fail "the UUID changed across a restart: $before_uuid -> $after_uuid"
[ "$(power)" = "On" ] && pass "the guest is still On after the adapter restarted" || fail "power state lost across restart"

printf '\n== 6. power-off, and the guest really goes down ==\n'
body=$(curl -s -u "$user:$pw" -X POST -H 'Content-Type: application/json' \
  -d '{"ResetType":"ForceOff"}' "$URL/Systems/$GUEST/Actions/ComputerSystem.Reset")
reported=$(printf '%s' "$body" | python3 -c "import json,sys; print(json.load(sys.stdin).get('PowerState'))" 2>/dev/null)
[ "$reported" = "Off" ] && pass "the response reports PowerState Off" || fail "the response reports ${reported:-nothing}"
[ "$(power)" = "Off" ] && pass "a re-read reports Off" || fail "re-read reports $(power)"
gone=0
for i in $(seq 1 20); do [ -z "$(vmi_phase)" ] && { gone=1; break; }; sleep 3; done
[ "$gone" = 1 ] && pass "KubeVirt agrees: no VMI is left" || fail "the VMI still exists (phase $(vmi_phase))"

printf '\nredfish acceptance: %d passed, %d failed\n' "$PASS" "$FAIL"
exit "$FAIL"