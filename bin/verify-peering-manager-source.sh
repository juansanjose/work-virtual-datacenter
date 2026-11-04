#!/usr/bin/env bash
# Is Peering Manager an input to this fabric, or a display case?
#
# The fabric's neighbours are described by two sources, and they answer different questions:
#
#   inventory/fabric-a.yaml (and NetBox behind it)  what each device is, what it advertises
#   Peering Manager                                 which ASNs we peer with, from which local address,
#                                                   to which remote address, and whether the session is
#                                                   meant to be up
#
# This check makes the second one load-bearing: it derives the sessions from Peering Manager's API,
# requires them to agree with the inventory field for field, and requires the live fabric to match.
# A disagreement is reported with both sides, because "mismatch" alone tells nobody what to fix.
#
#   bin/verify-peering-manager-source.sh            full run, including the positive control
#   bin/verify-peering-manager-source.sh --no-drill the comparison only (what the control asserts on)
#
# Exit status is the number of failures, so a drill can assert on it.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
NS=peering-manager
OUT=artifacts/peering-manager
FIXTURE=inventory/fabric-a.yaml
NO_DRILL=""
[ "${1:-}" = "--no-drill" ] && NO_DRILL=1
PASS=0
FAIL=0

pass() { PASS=$((PASS + 1)); printf '  PASS  %s\n' "$*"; }
fail() { FAIL=$((FAIL + 1)); printf '  FAIL  %s\n' "$*"; }
say()  { printf '  %s\n' "$*"; }

pod=$(kubectl -n "$NS" get pods -l app=peering-manager --field-selector=status.phase=Running \
        -o jsonpath='{.items[0].metadata.name}' 2>/dev/null)

in_pod() {
  local script="$1"; shift
  kubectl -n "$NS" cp "platform/peering-manager/$script" "$pod:/tmp/$script" >/dev/null 2>&1
  kubectl -n "$NS" exec "$pod" -- /opt/peering-manager/venv/bin/python "/tmp/$script" "$@" 2>&1
}

# The device container for a node, from the inventory rather than guessed from a naming convention.
node_container() {
  python3 - "$FIXTURE" "$1" <<'PY'
import sys, yaml
for n in yaml.safe_load(open(sys.argv[1]))["nodes"]:
    if n["name"] == sys.argv[2]:
        print(n.get("container", ""))
PY
}

# "Established 65002", or "absent 0". FRR's own JSON, not a parse of rendered text.
peer_state() {
  local container="$1" peer="$2" f
  f=$(mktemp)
  docker exec "$container" vtysh -c 'show bgp summary json' >"$f" 2>/dev/null
  python3 - "$f" "$peer" <<'PY'
import json, sys
try:
    d = json.load(open(sys.argv[1]))
except Exception:
    print("no-summary 0"); raise SystemExit
p = ((d.get("ipv4Unicast") or {}).get("peers") or {}).get(sys.argv[2]) or {}
print(p.get("state", "absent"), p.get("remoteAs", 0))
PY
  rm -f "$f"
}

config_digest() {
  docker exec "$1" vtysh -c 'show running-config' 2>/dev/null | sha256sum | cut -c1-12
}

# ------------------------------------------------------------------ baseline, before anything is read
python3 - "$FIXTURE" > /tmp/pm-before.json <<'PY'
import json, subprocess, sys, yaml
digests = {}
for n in yaml.safe_load(open(sys.argv[1]))["nodes"]:
    out = subprocess.run(["docker", "exec", n["container"], "vtysh", "-c", "show running-config"],
                         capture_output=True, text=True).stdout
    import hashlib
    digests[n["name"]] = hashlib.sha256(out.encode()).hexdigest()[:12]
print(json.dumps(digests))
PY

restore() {
  if [ -n "${DRILL_SESSION:-}" ]; then
    in_pod drill-set-status.py "$DRILL_SESSION" enabled >/dev/null 2>&1
  fi
  ./bin/peering-manager-sessions.sh >/dev/null 2>&1
}
trap restore EXIT

printf '\n== 1. Peering Manager answers, and the reader normalises what it holds ==\n'
if ./bin/peering-manager-sessions.sh > /tmp/pm-read.log 2>&1 && [ -s "$OUT/sessions.json" ]; then
  pass "the reader produced a session list"
  grep -E "revision|->" /tmp/pm-read.log | sed 's/^/        /'
else
  fail "the reader could not produce a session list"
  sed 's/^/        /' /tmp/pm-read.log | head -20
fi

printf '\n== 2. the session list is content-addressed, so a re-read of unchanged data is not a diff ==\n'
if python3 - "$OUT" <<'PY'
import hashlib, json, pathlib, sys
out = pathlib.Path(sys.argv[1])
text = (out / "sessions.json").read_text()
snap = json.loads((out / "snapshot.json").read_text())
digest = hashlib.sha256(text.encode()).hexdigest()
problems = []
if snap.get("sessions_sha256") != digest:
    problems.append(f"snapshot says {snap.get('sessions_sha256')}, the file hashes to {digest}")
if snap.get("revision") != f"peering-manager/{digest[:12]}":
    problems.append(f"revision {snap.get('revision')} is not derived from the hash")
if snap.get("counts", {}).get("sessions") != len(json.loads(text)):
    problems.append("the session count in the snapshot does not match the rows")
for p in problems:
    print(f"        {p}")
sys.exit(1 if problems else 0)
PY
then pass "the snapshot describes exactly the sessions it was written with"; else fail "the snapshot and the session list disagree"; fi

printf '\n== 3. every session names a real node, and every node has a session ==\n'
if python3 - "$FIXTURE" "$OUT/sessions.json" <<'PY'
import json, sys, yaml
nodes = {n["name"] for n in yaml.safe_load(open(sys.argv[1]))["nodes"]}
sessions = json.load(open(sys.argv[2]))
seen = {s["device"] for s in sessions}
problems = [f"Peering Manager has a session for {d}, which is not in the inventory" for d in sorted(seen - nodes)]
problems += [f"the inventory has {n}, which Peering Manager has no session for" for n in sorted(nodes - seen)]
for p in problems:
    print(f"        {p}")
sys.exit(1 if problems else 0)
PY
then pass "the two sources describe the same devices"; else fail "the device sets differ"; fi

printf '\n== 4. the two sources agree on every neighbour, field for field ==\n'
if python3 - "$FIXTURE" "$OUT/sessions.json" <<'PY'
import json, sys, yaml
by_node = {n["name"]: n for n in yaml.safe_load(open(sys.argv[1]))["nodes"]}
problems = []
for s in json.load(open(sys.argv[2])):
    node = by_node.get(s["device"])
    if not node:
        continue
    if node.get("asn") != s["local_asn"]:
        problems.append(f"{s['device']}: inventory AS{node.get('asn')}, Peering Manager AS{s['local_asn']}")
    wanted = {p["address"]: p for p in node.get("peers", [])}
    peer = wanted.get(s["peer_address"])
    if not peer:
        problems.append(f"{s['device']}: Peering Manager peers with {s['peer_address']}; "
                        f"the inventory lists {sorted(wanted) or 'none'}")
    elif peer["asn"] != s["peer_asn"]:
        problems.append(f"{s['device']} -> {s['peer_address']}: inventory AS{peer['asn']}, "
                        f"Peering Manager AS{s['peer_asn']}")
    if not [i for i in node.get("interfaces", []) if i.get("ipv4") == s["local_address"]]:
        have = [i.get("ipv4") for i in node.get("interfaces", [])]
        problems.append(f"{s['device']}: Peering Manager sources the session from {s['local_address']}; "
                        f"the inventory gives that device {have}")
for p in problems:
    print(f"        {p}")
sys.exit(1 if problems else 0)
PY
then pass "Peering Manager and the inventory agree on ASN, peer address and local source address"; else fail "the two sources disagree about a neighbour"; fi

printf '\n== 5. the live fabric carries every session Peering Manager says is enabled ==\n'
python3 - "$FIXTURE" "$OUT/sessions.json" > /tmp/pm-expect.txt <<'PY'
import json, sys, yaml
by_node = {n["name"]: n for n in yaml.safe_load(open(sys.argv[1]))["nodes"]}
for s in json.load(open(sys.argv[2])):
    print(f"{s['device']}\t{s['peer_address']}\t{s['peer_asn']}\t{s['status']}\t"
          f"{by_node.get(s['device'], {}).get('container', '')}")
PY
while IFS=$'\t' read -r device peer peer_asn status container; do
  [ -z "$device" ] && continue
  read -r state remote_as <<<"$(peer_state "$container" "$peer")"
  if [ "$status" = "enabled" ]; then
    if [ "$state" = "Established" ] && [ "$remote_as" = "$peer_asn" ]; then
      pass "$device -> $peer Established with AS$remote_as, as Peering Manager says"
    else
      fail "$device -> $peer: Peering Manager says enabled AS$peer_asn, the device says $state AS$remote_as"
    fi
  else
    if [ "$state" = "Established" ]; then
      fail "$device -> $peer: Peering Manager says the session is disabled, the device has it up"
    else
      pass "$device -> $peer: disabled in Peering Manager and down on the device ($state)"
    fi
  fi
done < /tmp/pm-expect.txt

printf '\n== 6. and carries no session Peering Manager does not know about ==\n'
python3 - "$FIXTURE" "$OUT/sessions.json" > /tmp/pm-known.txt <<'PY'
import json, sys, yaml
by_node = {n["name"]: n for n in yaml.safe_load(open(sys.argv[1]))["nodes"]}
known = {}
for s in json.load(open(sys.argv[2])):
    known.setdefault(s["device"], set()).add(s["peer_address"])
for device, peers in sorted(known.items()):
    print(f"{device}\t{by_node.get(device, {}).get('container', '')}\t{','.join(sorted(peers))}")
PY
unknown=0
while IFS=$'\t' read -r device container peers; do
  [ -z "$device" ] && continue
  f=$(mktemp)
  docker exec "$container" vtysh -c 'show bgp summary json' >"$f" 2>/dev/null
  out=$(python3 - "$f" "$peers" "$device" <<'PY'
import json, sys
known = set(sys.argv[2].split(",")) if sys.argv[2] else set()
try:
    d = json.load(open(sys.argv[1]))
except Exception:
    raise SystemExit
for addr, p in (((d.get("ipv4Unicast") or {}).get("peers")) or {}).items():
    if p.get("state") == "Established" and addr not in known:
        print(f"        {sys.argv[3]}: {addr} AS{p.get('remoteAs')} is Established but "
              f"Peering Manager does not list it")
PY
)
  rm -f "$f"
  if [ -n "$out" ]; then printf '%s\n' "$out"; unknown=$((unknown + 1)); fi
done < /tmp/pm-known.txt
if [ "$unknown" -eq 0 ]; then
  pass "every Established eBGP neighbour is one Peering Manager lists"
else
  fail "$unknown device(s) have a neighbour Peering Manager does not know about"
fi

printf '\n== 7. positive control: move the input, and the check must notice ==\n'
if [ -n "$NO_DRILL" ]; then
  say "skipped (--no-drill: this is the comparison the control asserts on)"
else
  session_id=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))[0]["session_id"])' "$OUT/sessions.json" 2>/dev/null)
  before_rev=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["revision"])' "$OUT/snapshot.json" 2>/dev/null)
  if [ -n "$session_id" ] && [ -n "$pod" ]; then
    DRILL_SESSION="$session_id"
    out=$(in_pod drill-set-status.py "$session_id" disabled)
    if printf '%s' "$out" | grep -q '"now": "disabled"'; then
      moved=$(printf '%s' "$out" | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["device"], "->", d["peer"], d["was"], "->", d["now"])' 2>/dev/null)
      pass "a session was disabled in Peering Manager ($moved)"
      ./bin/peering-manager-sessions.sh >/dev/null 2>&1
      after_rev=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["revision"])' "$OUT/snapshot.json" 2>/dev/null)
      if [ "$before_rev" != "$after_rev" ]; then
        pass "the revision moved with the input: $before_rev -> $after_rev"
      else
        fail "the revision did not move although the input changed ($after_rev)"
      fi
      rc=0
      ./bin/verify-peering-manager-source.sh --no-drill > /tmp/pm-with-drift.log 2>&1 || rc=$?
      if [ "$rc" -ne 0 ] && grep -q "Peering Manager says the session is disabled" /tmp/pm-with-drift.log; then
        pass "the comparison failed for the right reason (exit $rc) instead of passing"
        grep -m1 "Peering Manager says the session is disabled" /tmp/pm-with-drift.log | sed 's/^/        /'
      else
        fail "the comparison did not report the disabled session (exit $rc)"
        grep -E "FAIL|passed," /tmp/pm-with-drift.log | sed 's/^/        /'
      fi
      in_pod drill-set-status.py "$session_id" enabled >/dev/null 2>&1
      DRILL_SESSION=""
      ./bin/peering-manager-sessions.sh >/dev/null 2>&1
      restored=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["revision"])' "$OUT/snapshot.json" 2>/dev/null)
      if [ "$restored" = "$before_rev" ]; then
        pass "restoring the input restored the revision: $restored"
      else
        fail "after restoring, the revision is $restored, not $before_rev"
      fi
    else
      fail "could not disable a session for the positive control: $out"
    fi
  else
    fail "no session id or no pod, so the control cannot run"
  fi
fi

printf '\n== 8. reading Peering Manager does not touch a device ==\n'
changed=0; compared=0
while IFS=$'\t' read -r device container peers; do
  [ -z "$device" ] && continue
  now=$(config_digest "$container")
  was=$(python3 -c 'import json,sys; print(json.load(open("/tmp/pm-before.json")).get(sys.argv[1], ""))' "$device")
  compared=$((compared + 1))
  if [ "$was" = "$now" ]; then :; else
    fail "$device: running configuration changed during a read-only check ($was -> $now)"; changed=$((changed + 1))
  fi
done < /tmp/pm-known.txt
if [ "$changed" -eq 0 ] && [ "$compared" -ge 1 ]; then
  pass "all $compared device(s) have the same running configuration as before the check"
elif [ "$compared" -eq 0 ]; then
  fail "no device was compared, so this check proves nothing"
fi

printf '\npeering manager as an input: %d passed, %d failed\n' "$PASS" "$FAIL"
exit "$FAIL"