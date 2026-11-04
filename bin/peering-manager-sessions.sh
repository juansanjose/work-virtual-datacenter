#!/usr/bin/env bash
# Derive this fabric's BGP sessions from Peering Manager and record the revision they came from.
#
# Writes:
#   artifacts/peering-manager/sessions.json   the normalised sessions, one row per neighbour
#   artifacts/peering-manager/snapshot.json   counts, the hash of that text, and the revision
#
# The reader runs inside the Peering Manager container, because its API is only reachable there, and
# prints one JSON document holding the sessions text and the hash of that text. This script writes the
# text verbatim and then checks the file's hash against the one the reader claimed, so the snapshot
# cannot describe a session list that was not the one written.
#
#   bin/peering-manager-sessions.sh
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
NS=peering-manager
OUT=artifacts/peering-manager
TOKEN=/srv/vdc/peering-manager/api-token

say() { printf '  %s\n' "$*"; }

if [ ! -s "$TOKEN" ]; then
  say "no API token at $TOKEN -- run bin/deploy-peering-manager.sh --seed first"
  exit 1
fi

pod=$(kubectl -n "$NS" get pods -l app=peering-manager --field-selector=status.phase=Running \
        -o jsonpath='{.items[0].metadata.name}' 2>/dev/null)
if [ -z "$pod" ]; then
  say "no running peering-manager pod in namespace $NS"
  exit 1
fi

# The token goes into the pod as a file rather than on a command line, which would land in a process list.
tr -d '[:space:]' < "$TOKEN" > /tmp/pm-token.$$
kubectl -n "$NS" cp /tmp/pm-token.$$ "$pod:/tmp/pm-token" >/dev/null 2>&1
rm -f /tmp/pm-token.$$
kubectl -n "$NS" cp platform/peering-manager/to_sessions.py "$pod:/tmp/to_sessions.py" >/dev/null 2>&1

out=$(kubectl -n "$NS" exec "$pod" -- /opt/peering-manager/venv/bin/python /tmp/to_sessions.py 2>&1)
if [ $? -ne 0 ] || [ -z "$out" ]; then
  say "the reader failed inside the pod:"
  printf '%s\n' "$out" | sed 's/^/    /' | head -20
  exit 1
fi

mkdir -p "$OUT"
# The document goes through a file, not stdin: the heredoc below is the program, so stdin is taken.
printf '%s' "$out" > /tmp/pm-read.$$.json
if ! python3 - "$OUT" /tmp/pm-read.$$.json <<'PY'
import json, hashlib, pathlib, sys

out = pathlib.Path(sys.argv[1])
doc = json.load(open(sys.argv[2]))
text = doc["sessions_text"]
claimed = doc["sha256"]

actual = hashlib.sha256(text.encode()).hexdigest()
if actual != claimed:
    print(f"    the reader claimed {claimed} but the text hashes to {actual}")
    sys.exit(1)

(out / "sessions.json").write_text(text)
(out / "snapshot.json").write_text(json.dumps(doc["snapshot"], indent=2) + "\n")
snap = doc["snapshot"]
print(f"  wrote {out}/sessions.json, sha256 {actual[:12]}")
print(f"  revision {snap['revision']}   "
      f"({snap['counts']['sessions']} session(s), {snap['counts']['devices']} device(s), "
      f"{snap['counts']['enabled']} enabled)")
for s in json.loads(text):
    print(f"    {s['device']:<8} AS{s['local_asn']} {s['local_address']:<14} -> "
          f"{s['peer_address']:<12} AS{s['peer_asn']}  {s['status']}")
PY
then
  rm -f /tmp/pm-read.$$.json
  say "the derived session list is inconsistent with what the reader claimed"
  exit 1
fi
rm -f /tmp/pm-read.$$.json