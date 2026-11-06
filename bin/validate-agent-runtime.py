#!/usr/bin/env python3
"""Refresh fixed Nous model/pricing readiness without running inference."""
import argparse
import contextlib
import datetime
import io
import json
import math
import os
from pathlib import Path
import re
import stat
import subprocess
import sys
import tempfile

MODELS = ('deepseek/deepseek-v4.1-flash-1017', 'qwen/qwen3.8-flash')
TEAMS = ('virtualization', 'compute', 'kubernetes', 'slurm', 'networking', 'baremetal', 'monitoring', 'go')


def atomic_json(path, value, mode=None):
    path = Path(path)
    prior = path.stat() if path.exists() else None
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(mode='w', dir=path.parent, delete=False) as stream:
        temporary = Path(stream.name)
        try:
            os.fchmod(stream.fileno(), mode if mode is not None else (stat.S_IMODE(prior.st_mode) if prior else 0o600))
            if prior and os.geteuid() == 0:
                os.fchown(stream.fileno(), prior.st_uid, prior.st_gid)
            json.dump(value, stream, indent=2, allow_nan=False)
            stream.write('\n')
            stream.flush()
            os.fsync(stream.fileno())
            os.replace(temporary, path)
            directory = os.open(path.parent, os.O_RDONLY | os.O_DIRECTORY)
            try:
                os.fsync(directory)
            finally:
                os.close(directory)
        finally:
            temporary.unlink(missing_ok=True)


def approved_gate(config, gate):
    image = config.get('image', '')
    if not re.fullmatch(r'nousresearch/hermes-agent@sha256:[a-f0-9]{64}', image):
        raise ValueError('pinned worker image required')
    if not gate.get('enabled') or gate.get('model') != MODELS[0] or gate.get('image') != image or not gate.get('validated_at'):
        raise ValueError('initial operator-validated runtime gate required')


def fetch_models():
    # Use the installed trusted SDK's existing Nous authentication/refresh path.
    # No model completion, other provider, channel or routing code is invoked.
    with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
        sys.path.insert(0, '/root/.hermes/hermes-agent')
        import hermes_bootstrap  # noqa: F401
        from hermes_cli.auth_nous import resolve_nous_runtime_credentials
        import httpx
        credentials = resolve_nous_runtime_credentials(timeout_seconds=15)
        base = (credentials.get('base_url') or credentials.get('inference_base_url') or '').rstrip('/')
        key = credentials.get('api_key') or credentials.get('access_token')
        if base != 'https://inference-api.nousresearch.com/v1' or not key:
            raise ValueError('fixed direct Nous endpoint required')
        response = httpx.get(base + '/models', headers={'Authorization': 'Bearer ' + key}, timeout=20, follow_redirects=False)
        response.raise_for_status()
        return response.json()['data']


def refresh(config_path, gate_path, models, root_home, now):
    config_path, gate_path, root_home = Path(config_path), Path(gate_path), Path(root_home)
    config, gate = json.loads(config_path.read_text()), json.loads(gate_path.read_text())
    approved_gate(config, gate)
    selected = [m for m in models if m.get('id') in MODELS]
    if len(selected) != 2 or {m['id'] for m in selected} != set(MODELS):
        raise ValueError('both fixed models must be available exactly once')
    prices = {}
    for model in selected:
        p = model['pricing']
        price = dict(input=float(p['prompt']), output=float(p['completion']), cache_read=float(p.get('input_cache_read', p['prompt'])))
        if not all(math.isfinite(x) for x in price.values()) or price['input'] <= 0 or price['output'] <= 0 or price['cache_read'] < 0:
            raise ValueError('complete finite token prices required')
        prices[model['id']] = price
    auth = json.loads((root_home / 'auth.json').read_text())
    nous = auth.get('providers', {}).get('nous')
    if not isinstance(nous, dict):
        raise ValueError('existing Nous provider authentication required')
    snapshot = {k: auth[k] for k in ('version', 'updated_at') if k in auth}
    snapshot.update(providers={'nous': nous}, active_provider='nous')
    if isinstance(auth.get('credential_pool'), dict) and 'nous' in auth['credential_pool']:
        snapshot['credential_pool'] = {'nous': auth['credential_pool']['nous']}
    for team in TEAMS:
        profile = Path(config['profile_root']) / ('vdc-' + team)
        if profile.is_dir():
            atomic_json(profile / 'auth.json', snapshot)
    if prices != config.get('pricing', {}):
        raise ValueError('catalog prices changed; operator configuration update required')
    atomic_json(Path(config['state_dir']) / 'nous-models.json', selected)
    # Authorization and executor settings are operator-owned and never rewritten.
    # A concurrent revocation remains authoritative even after this metadata write.
    current_gate = json.loads(gate_path.read_text())
    approved_gate(config, current_gate)
    atomic_json(gate_path.with_name('runtime-metadata.json'), dict(model=MODELS[0], image=config['image'], validated_at=now.isoformat()), mode=0o644)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--config', default='/etc/vdc-agents/executor.json')
    parser.add_argument('--gate', default='/etc/vdc-agents/runtime-gate.json')
    parser.add_argument('--root-home', default='/root/.hermes')
    args = parser.parse_args()
    if os.geteuid() != 0:
        raise SystemExit('operator runtime context required')
    try:
        config, gate = json.loads(Path(args.config).read_text()), json.loads(Path(args.gate).read_text())
        approved_gate(config, gate)
        digests = json.loads(subprocess.check_output(['docker', 'image', 'inspect', '--format', '{{json .RepoDigests}}', config['image']], timeout=10))
        if config['image'] not in (digests or []):
            raise ValueError('exact pinned local worker image is unavailable')
        refresh(args.config, args.gate, fetch_models(), args.root_home, datetime.datetime.now(datetime.timezone.utc))
    except Exception as error:
        # Never put provider errors, response bodies or credentials into logs.
        try:
            gate = json.loads(Path(args.gate).read_text())
            if gate.get('enabled'):
                atomic_json(Path(args.gate).with_name('runtime-metadata.json'), dict(error=type(error).__name__), mode=0o644)
        except (OSError, ValueError):
            pass
        raise SystemExit('Runtime metadata validation failed (' + type(error).__name__ + '); new dispatch stays gated until recovery.')
    print('Validated pinned worker image and both direct Nous model prices; no inference performed.')


if __name__ == '__main__':
    main()
