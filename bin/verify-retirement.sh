#!/usr/bin/env bash
# Audit the retirement archive: does inventory/retirement.yaml still describe what is on this host?
#
# Read-only. Nothing here starts, stops, creates or destroys anything, because an audit that can
# change the state it is auditing is not an audit.
#
# The claim being checked is narrow and falsifiable: for each of the seven stopped lab VMs, the
# inventory says which volumes exist, which snapshots back them up, what size they are, and that the
# VM config has been captured. Each of those is compared with the host.
#
#   bin/verify-retirement.sh
#
# Exit status is the number of failures, so a drill or a delete step can assert on it.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"
INVENTORY=inventory/retirement.yaml
CONFIGS=recovered/vm-configs
TAG=retire-20261104
POOL=lab-ssd
PASS=0
FAIL=0

pass() { PASS=$((PASS + 1)); printf '  PASS  %s\n' "$*"; }
fail() { FAIL=$((FAIL + 1)); printf '  FAIL  %s\n' "$*"; }
say()  { printf '  %s\n' "$*"; }

[ -r "$INVENTORY" ] || { say "no $INVENTORY"; exit 1; }

# The inventory as tab-separated rows, so the shell can loop without a YAML dependency in the checks.
python3 - "$INVENTORY" > /tmp/retire-rows.txt <<'PY'
import sys, yaml
inv = yaml.safe_load(open(sys.argv[1]))
def zfs_name(proxmox_id):
    """lab-ssd:vm-110-disk-0 is how Proxmox names a volume; ZFS wants lab-ssd/vm-110-disk-0."""
    return proxmox_id.replace(":", "/", 1)


for a in inv["assets"]:
    disk = a["disk"]
    vol = zfs_name(disk.split("(")[0].strip())
    size = disk.split("(")[1].split(",")[0].strip()
    print(f"{a['id']}\t{a['name']}\t{a['state']}\t{a['disposition']}\t{vol}\t{size}\t"
          f"{zfs_name(a['cloudinit'])}\t{a.get('validation_required_before_delete', False)}")
PY

printf '\n== 1. every asset the inventory names still exists as a VM ==\n'
qm list 2>/dev/null | awk 'NR>1 {print $1}' | sort -n > /tmp/vm-ids.txt
while IFS=$'\t' read -r id name state disposition vol size cloudinit _; do
  if grep -qx "$id" /tmp/vm-ids.txt; then
    pass "$id $name exists"
  else
    fail "$id $name is in the inventory but not on the host (already deleted?)"
  fi
done < /tmp/retire-rows.txt

printf '\n== 2. and every one of them is stopped ==\n'
while IFS=$'\t' read -r id name state _ _ _ _ _; do
  actual=$(qm status "$id" 2>/dev/null | awk '{print $2}')
  if [ "$actual" = "stopped" ]; then
    pass "$id $name is stopped, as recorded"
  else
    fail "$id $name: inventory says $state, the host says ${actual:-unknown}"
  fi
done < /tmp/retire-rows.txt

printf '\n== 3. the disk and cloud-init volumes it names exist on the pool ==\n'
while IFS=$'\t' read -r id name _ _ vol size cloudinit _; do
  for v in "$vol" "$cloudinit"; do
    if zfs list -H -o name "$v" >/dev/null 2>&1; then
      pass "volume $v exists"
    else
      fail "volume $v is missing from the pool"
    fi
  done
done < /tmp/retire-rows.txt

printf '\n== 4. each asset has both snapshots under @%s ==\n' "$TAG"
while IFS=$'\t' read -r id name _ _ vol _ cloudinit _; do
  for v in "$vol" "$cloudinit"; do
    if zfs list -t snapshot -H -o name "$v@$TAG" >/dev/null 2>&1; then
      pass "snapshot $v@$TAG exists"
    else
      fail "snapshot $v@$TAG is missing: this asset has no archive"
    fi
  done
done < /tmp/retire-rows.txt
total=$(zfs list -t snapshot -H -o name 2>/dev/null | grep -c "@$TAG")
claimed=$(python3 -c 'import yaml,sys; print(yaml.safe_load(open(sys.argv[1]))["archive"]["count"])' "$INVENTORY")
if [ "$total" = "$claimed" ]; then
  pass "the pool holds $total snapshots tagged @$TAG, as the inventory claims"
else
  fail "the pool holds $total snapshots tagged @$TAG; the inventory claims $claimed"
fi

printf '\n== 5. the captured config is present, and still the config the VM has ==\n'
while IFS=$'\t' read -r id name _ _ _ _ _ _; do
  cfg="$CONFIGS/vm-$id-$name.conf"
  if [ ! -s "$cfg" ]; then
    fail "$cfg is missing"
    continue
  fi
  qm config "$id" 2>/dev/null > /tmp/retire-live.conf
  if diff -q "$cfg" /tmp/retire-live.conf >/dev/null 2>&1; then
    pass "$id $name config captured and still identical ($(wc -l < "$cfg") lines)"
  else
    # A capture that no longer matches is worse than no capture: it reads like an archive.
    fail "$id $name: the captured config differs from the live one"
    diff "$cfg" /tmp/retire-live.conf | head -6 | sed 's/^/        /'
  fi
done < /tmp/retire-rows.txt

printf '\n== 6. the disk sizes in the inventory are the real ones ==\n'
while IFS=$'\t' read -r id name _ _ vol size _ _; do
  actual=$(zfs list -H -p -o volsize "$vol" 2>/dev/null | awk '{print $1}')
  human=$(numfmt --from=iec "${size}" 2>/dev/null || echo 0)
  if [ -n "$actual" ] && [ "$actual" = "$human" ]; then
    pass "$id $name disk is $size, as claimed"
  else
    fail "$id $name: inventory claims $size ($human bytes), pool says ${actual:-nothing}"
  fi
done < /tmp/retire-rows.txt

printf '\n== 7. no VM on this host is unclassified ==\n'
# Active experiment VMs are inventoried separately; they are not retirement candidates.
python3 - <<'PYACTIVE' > /tmp/retire-active-rows.txt
import yaml
inv = yaml.safe_load(open("inventory/lab.yaml"))
for vm in inv["vms"].get("lab_active", []):
    print(f"{vm['id']}\t{vm['name']}")
PYACTIVE
while IFS=$'\t' read -r id name; do
  actual=$(qm config "$id" 2>/dev/null | sed -n 's/^name: //p')
  if [ "$actual" = "$name" ]; then
    pass "$id $name is classified as an active experiment, not a retirement candidate"
  else
    fail "$id active experiment identity differs: expected $name, got $actual"
  fi
done < /tmp/retire-active-rows.txt
unclassified=0
while read -r id; do
  case "$id" in 100|101|102) continue ;; esac
  if cut -f1 /tmp/retire-active-rows.txt | grep -qx "$id"; then continue; fi
  if ! awk -F'\t' '{print $1}' /tmp/retire-rows.txt | grep -qx "$id"; then
    fail "VM $id is on the host and in no disposition: $(qm config "$id" 2>/dev/null | grep -m1 '^name:' | cut -d' ' -f2-)"
    unclassified=$((unclassified + 1))
  fi
done < /tmp/vm-ids.txt
[ "$unclassified" -eq 0 ] && pass "every VM is adopted, an active experiment, or an inventoried retirement asset"

printf '\n== 8. adopted cluster VMs are running and are not retirement candidates ==\n'
for id in 100 101 102; do
  st=$(qm status "$id" 2>/dev/null | awk '{print $2}')
  if [ "$st" = "running" ]; then
    pass "$id is running, as it must be"
  else
    fail "$id is $st: the adopted cluster is not a retirement candidate"
  fi
done

printf '\n== what disposal would reclaim (informational) ==\n'
python3 - "$INVENTORY" <<'PY'
import subprocess, sys, yaml
inv = yaml.safe_load(open(sys.argv[1]))
rows = []
for a in inv["assets"]:
    total = 0
    for vol in (a["disk"].split("(")[0].strip().replace(":", "/", 1),
                a["cloudinit"].replace(":", "/", 1)):
        # -p asks for exact bytes, so nothing here has to parse "3.44G".
        out = subprocess.run(["zfs", "list", "-H", "-p", "-o", "used", vol],
                             capture_output=True, text=True).stdout.strip()
        total += int(out or 0)
    rows.append((a["id"], a["name"], a["disposition"], total))
by_disp = {}
for _, _, d, used in rows:
    by_disp.setdefault(d, [0, 0])
    by_disp[d][0] += 1
    by_disp[d][1] += used
for d, (n, used) in sorted(by_disp.items()):
    print(f"  {d:<10} {n} asset(s), {used/1024**3:.2f} GiB of thin volumes")
print(f"  every asset together: {sum(r[3] for r in rows)/1024**3:.2f} GiB")
print("  (that is what the volumes occupy, not their 30G nominal size)")
PY

printf '\nretirement audit: %d passed, %d failed\n' "$PASS" "$FAIL"
exit "$FAIL"