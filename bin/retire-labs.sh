#!/usr/bin/env bash
# Destroy retired lab VMs, but only when the evidence says it is safe.
#
# Dry by default. `--apply <id>...` destroys those VMs and their volumes.
#
# Three guards, in this order, because an irreversible action deserves more than one:
#
#   1. the retirement audit must pass (bin/verify-retirement.sh), so nothing is deleted on the strength
#      of an inventory nobody checked against the host
#   2. the asset needs replacement evidence or explicit approval to remove the capability
#   3. the adopted cluster (100-102) is refused outright, whatever the arguments say
#
#   bin/retire-labs.sh                 what would be destroyed, and what is refused and why
#   bin/retire-labs.sh --apply 110 113 destroy exactly those
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
INVENTORY=inventory/retirement.yaml
say() { printf '  %s\n' "$*"; }

apply=""
want=()
while [ $# -gt 0 ]; do
  case "$1" in
    --apply) apply=1 ;;
    -h|--help) sed -n '2,18p' "${BASH_SOURCE[0]}"; exit 0 ;;
    *) want+=("$1") ;;
  esac
  shift
done

[ -r "$INVENTORY" ] || { say "no $INVENTORY"; exit 1; }

# ---- guard 1: the audit --------------------------------------------------------------------------
say "audit first (bin/verify-retirement.sh):"
./bin/verify-retirement.sh > /tmp/retire-audit.log 2>&1
audit_rc=$?
tail -1 /tmp/retire-audit.log | sed 's/^/  /'
if [ -n "$apply" ] && [ "$audit_rc" -ne 0 ]; then
  say "refusing to destroy anything: the audit reports $audit_rc failure(s)."
  say "the inventory does not describe this host, so it is not evidence for a deletion."
  grep -E "^  FAIL|^    FAIL" /tmp/retire-audit.log | head -10 | sed 's/^/  /'
  exit 1
fi

# ---- guard 2 and the refusals --------------------------------------------------------------------
python3 - "$INVENTORY" "${want[@]:-}" <<'PY' > /tmp/retire-plan.txt
import sys, yaml

inv = yaml.safe_load(open(sys.argv[1]))
asked = [int(a) for a in sys.argv[2:] if a]
eligible, refused = [], []
for a in inv["assets"]:
    why = None
    if a["id"] in (100, 101, 102):
        why = "the adopted cluster is not a retirement candidate"
    elif a.get("state") == "retired":
        why = "already retired"
    elif not (a.get("replacement_verified") or a.get("removal_approved")):
        why = "no verified replacement or explicit removal approval"
    elif not a.get("validation_required_before_delete"):
        why = "the inventory does not require validation for this asset, which is unexpected"
    (refused if why else eligible).append((a["id"], a["name"], a["disposition"], why))

for id_, name, disp, why in eligible:
    print(f"ELIGIBLE\t{id_}\t{name}\t{disp}")
for id_, name, disp, why in refused:
    print(f"REFUSED\t{id_}\t{name}\t{why}")
if asked:
    unknown = sorted(set(asked) - {a["id"] for a in inv["assets"]})
    for i in unknown:
        print(f"UNKNOWN\t{i}\t-\tthe inventory has no such asset")
PY

if [ -z "$apply" ]; then
  say "eligible to destroy (audit clean, replacement verified):"
  grep -P '^ELIGIBLE\t' /tmp/retire-plan.txt | cut -f2- | awk -F'\t' '{printf "    %s %-10s %s\n", $1, $2, $3}' || say "    none"
  say "refused:"
  grep -P '^REFUSED\t' /tmp/retire-plan.txt | cut -f2- | awk -F'\t' '{printf "    %s %-10s %s\n", $1, $2, $3}' || true
  grep -P '^UNKNOWN\t' /tmp/retire-plan.txt | cut -f2- | awk -F'\t' '{printf "    %s %-10s %s\n", $1, $2, $3}' || true
  say ""
  say "nothing was destroyed. bin/retire-labs.sh --apply <id>... to proceed."
  exit 0
fi

# ---- guard 2, enforced on the requested ids -------------------------------------------------------
eligible_ids=$(grep -P '^ELIGIBLE\t' /tmp/retire-plan.txt | cut -f2 | tr '\n' ' ')
refused_ids=$(grep -P '^REFUSED\t' /tmp/retire-plan.txt | cut -f2 | tr '\n' ' ')
if [ ${#want[@]} -eq 0 ]; then
  say "refusing: --apply needs at least one id (available: $eligible_ids)"
  exit 1
fi
for id in "${want[@]}"; do
  case " $eligible_ids " in
    *" $id "*) ;;
    *) say "refusing to destroy $id:"; grep -P "^REFUSED\t$id\t" /tmp/retire-plan.txt | cut -f2- | awk -F'\t' '{printf "  %s: %s\n", $2, $3}'
       say "  (eligible: $eligible_ids)"; exit 1 ;;
  esac
done

# ---- destroy --------------------------------------------------------------------------------------
for id in "${want[@]}"; do
  name=$(qm config "$id" 2>/dev/null | awk -F': ' '/^name:/ {print $2}')
  vols=$(qm config "$id" 2>/dev/null | grep -oE '(scsi|virtio|ide|sata)[0-9]+: [^,]+' | cut -d' ' -f2)
  say "destroying $id ${name:-}: $(echo "$vols" | tr '\n' ' ')"
  if ! qm destroy "$id" --purge --destroy-unreferenced-disks 1 2>&1 | sed 's/^/    /'; then
    say "qm destroy $id failed; stopping here rather than continuing with the rest"
    exit 1
  fi
  if qm status "$id" >/dev/null 2>&1; then
    say "  $id still exists after destroy: not reporting success"
    exit 1
  fi
  python3 - "$INVENTORY" "$id" <<'PYUPDATE'
from pathlib import Path
import sys, yaml
path = Path(sys.argv[1])
data = yaml.safe_load(path.read_text())
for asset in data['assets']:
    if asset['id'] == int(sys.argv[2]):
        asset['state'] = 'retired'
        from datetime import date
        asset['retired_on'] = date.today().isoformat()
tmp = path.with_suffix('.tmp')
tmp.write_text(yaml.safe_dump(data, sort_keys=False))
tmp.replace(path)
PYUPDATE
  if [ "$?" -ne 0 ]; then say "inventory update failed; stopping"; exit 1; fi
  say "  $id is gone; inventory updated"
done

say ""
say "re-run bin/verify-retirement.sh to verify absence and retained backups."
