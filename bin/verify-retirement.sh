#!/usr/bin/env bash
# Read-only: validate independent archives and the recorded present/retired state.
set -euo pipefail
cd "$(dirname "$0")/.."
python3 - <<'PY'
import hashlib
from pathlib import Path
import subprocess
import sys
import yaml

failures = 0

def check(ok, message):
    global failures
    print(('  PASS  ' if ok else '  FAIL  ') + message)
    failures += not ok

def run(*args):
    return subprocess.run(args, capture_output=True, text=True)

inv = yaml.safe_load(Path('inventory/retirement.yaml').read_text())
for asset in inv['assets']:
    vmid = str(asset['id'])
    check(asset['id'] not in (100, 101, 102, 130, 131, 132), f'{vmid} is a retirement asset')
    backup = Path(asset.get('backup_path', '/nonexistent'))
    digest = None
    if backup.is_file():
        with backup.open('rb') as stream:
            digest = hashlib.file_digest(stream, 'sha256').hexdigest()
    check(bool(digest) and digest == asset.get('backup_sha256'), f'{vmid} independent backup matches verified SHA256')
    check(asset.get('backup_verified') == 'zstd-test + vma-verify', f'{vmid} archive format and payload verification recorded')
    config = Path('recovered/vm-configs') / f"vm-{vmid}-{asset['name']}.conf"
    check(config.is_file() and config.stat().st_size > 0, f'{vmid} recovered configuration exists')
    status = run('qm', 'status', vmid)
    if asset['state'] == 'retired':
        check(status.returncode != 0, f'{vmid} retired VM is absent')
        for volume in (f'lab-ssd/vm-{vmid}-disk-0', f'lab-ssd/vm-{vmid}-cloudinit'):
            check(run('zfs', 'list', '-H', volume).returncode != 0, f'{volume} removed')
    else:
        check(status.returncode == 0 and status.stdout.strip() == 'status: stopped', f'{vmid} is stopped')
        actual = run('qm', 'config', vmid)
        check(actual.returncode == 0 and config.is_file() and actual.stdout == config.read_text(), f'{vmid} captured config matches')
for vmid in ('100', '101', '102'):
    result = run('qm', 'status', vmid)
    check(result.returncode == 0 and result.stdout.strip() == 'status: running', f'adopted VM {vmid} remains running')
print(f'retirement audit: {failures} failures')
sys.exit(bool(failures))
PY
