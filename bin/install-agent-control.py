#!/usr/bin/env python3
"""Install the control service on r640. Runtime dispatch stays gated off.

Run as root with --binary pointing at a build from this reviewed checkout.
Re-running preserves credentials and state. No lab resources are modified.
"""
import argparse
import grp
import json
import os
from pathlib import Path
import pwd as user_accounts
import secrets
import shutil
import subprocess
import time
import urllib.request


def run(*args):
    return subprocess.run(args, check=True, text=True, capture_output=True)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--binary', required=True)
    parser.add_argument('--mcp-binary', help='CGO_ENABLED=0 client binary for isolated review containers')
    parser.add_argument('--monitor-address', default='172.20.0.1:8741')
    args = parser.parse_args()
    if os.geteuid() != 0:
        raise SystemExit('run as root on r640')
    source = Path(__file__).resolve().parent.parent
    try:
        account = user_accounts.getpwnam('vdc-agents')
    except KeyError:
        run('useradd', '--system', '--home-dir', '/srv/vdc/agents', '--shell', '/usr/sbin/nologin', 'vdc-agents')
        account = user_accounts.getpwnam('vdc-agents')
    group = grp.getgrnam('vdc-agents').gr_gid
    state = Path('/srv/vdc/agents')
    state.mkdir(mode=0o700, parents=True, exist_ok=True)
    # The service may write its registry, not replace root-owned review capabilities,
    # snapshots or executor artifacts by renaming their parent directory.
    os.chown(state, 0, group)
    state.chmod(0o750)
    registry = state / 'state'
    registry.mkdir(mode=0o750, exist_ok=True)
    os.chown(registry, account.pw_uid, group)
    config = Path('/etc/vdc-agents')
    config.mkdir(mode=0o750, exist_ok=True)
    os.chown(config, 0, group)
    token_dir = config / 'tokens'
    token_dir.mkdir(mode=0o750, exist_ok=True)
    os.chown(token_dir, 0, group)
    principals = []
    for name, role in [('operator', 'operator'), ('console', 'coordinator'), ('monitor', 'read')]:
        token = token_dir / name
        if not token.exists():
            token.write_text(secrets.token_urlsafe(48) + '\n')
        token.chmod(0o640)
        os.chown(token, 0, group)
        principals.append(dict(name=name, role=role, token_file=str(token)))
        client = config / (name + '.json')
        if not client.exists():
            client.write_text(json.dumps(dict(url='http://127.0.0.1:8740', token_file=str(token)), indent=2) + '\n')
        client.chmod(0o640)
        os.chown(client, 0, group)
    server = config / 'server.json'
    if not server.exists():
        server.write_text(json.dumps(dict(listen='127.0.0.1:8740', monitor_listen=args.monitor_address,
            state_dir=str(state / 'state'), principals=principals,
            temporal='127.0.0.1:7233', nats='nats://127.0.0.1:4222',
            prometheus='http://192.168.1.36:9091', enable_dispatch=False,
            runtime_gate='/etc/vdc-agents/runtime-gate.json',
            herdr_binary='/usr/local/libexec/vdc-agent-hc', runner='/usr/local/libexec/vdc-agent-runner'), indent=2) + '\n')
    server.chmod(0o640)
    os.chown(server, 0, group)
    monitoring = config / 'monitoring'
    monitoring.mkdir(mode=0o700, exist_ok=True)
    monitor_token = (token_dir / 'monitor').read_text().strip()
    if (monitoring / 'prometheus.token').exists():
        (monitoring / 'prometheus.token').chmod(0o600)
    (monitoring / 'prometheus.token').write_text(monitor_token + '\n')
    (monitoring / 'prometheus.token').chmod(0o444)  # root-only parent; readable through container bind mount
    (monitoring / 'grafana.env').write_text('VDC_AGENT_MONITOR_TOKEN=' + monitor_token + '\n')
    (monitoring / 'grafana.env').chmod(0o600)
    if args.mcp_binary:
        shutil.copy2(args.mcp_binary, '/usr/local/bin/.vdc-agent-mcp.new')
        Path('/usr/local/bin/.vdc-agent-mcp.new').chmod(0o755)
        os.replace('/usr/local/bin/.vdc-agent-mcp.new', '/usr/local/bin/vdc-agent-mcp')
    shutil.copy2(args.binary, '/usr/local/bin/.vdc-agent-control.new')
    Path('/usr/local/bin/.vdc-agent-control.new').chmod(0o755)
    os.replace('/usr/local/bin/.vdc-agent-control.new', '/usr/local/bin/vdc-agent-control')
    shutil.copy2(source / 'platform/agents/vdc-agents.service', '/etc/systemd/system/vdc-agents.service')
    for filename in ('vdc-agent-executor.service', 'vdc-agents.slice', 'vdc-agent-network.service', 'vdc-agent-runtime-validation.service', 'vdc-agent-runtime-validation.timer'):
        shutil.copy2(source / 'platform/agents' / filename, Path('/etc/systemd/system') / filename)
    Path('/usr/local/libexec').mkdir(exist_ok=True)
    for filename in ('vdc-agent-hc', 'vdc-agent-runner', 'vdc-agent-reviewer', 'vdc-agent-network', 'vdc-agent-researcher'):
        shutil.copy2(source / 'platform/agents' / filename, Path('/usr/local/libexec') / filename)
        Path('/usr/local/libexec', filename).chmod(0o755)
    shutil.copy2(source / 'bin/validate-agent-runtime.py', '/usr/local/libexec/vdc-validate-agent-runtime')
    Path('/usr/local/libexec/vdc-validate-agent-runtime').chmod(0o755)
    executor = config / 'executor.json'
    if not executor.exists():
        executor.write_text(json.dumps(dict(socket='/run/vdc-agent-executor/herdr.sock',
            state_dir=str(state), herdr_binary='/root/.local/bin/herdr-core',
            runner='/usr/local/libexec/vdc-agent-runner', reviewer_runner='/usr/local/libexec/vdc-agent-reviewer', research_runner='/usr/local/libexec/vdc-agent-researcher',
            enable_github=False, auto_merge=False,
            image='nousresearch/hermes-agent@sha256:adb7890916de63245523492be8f68f9d2095fecbec4e2a6dab7960381f0fc002',
            profile_root=str(state / 'profiles'),
            repositories={'github.com/juansanjose/work-virtual-datacenter': '/root/work/virtual-datacenter'},
            pricing={}), indent=2) + '\n')
    executor.chmod(0o600)
    settings = json.loads(executor.read_text())
    settings.setdefault('research_runner', '/usr/local/libexec/vdc-agent-researcher')
    settings.setdefault('mcp_binary', '/usr/local/bin/vdc-agent-mcp')
    executor.write_text(json.dumps(settings, indent=2) + '\n')
    catalog = state / 'nous-models.json'
    if catalog.exists():
        settings = json.loads(executor.read_text())
        prices = {}
        for model in json.loads(catalog.read_text()):
            pricing = model.get('pricing', {})
            if pricing.get('prompt') and pricing.get('completion'):
                prices[model['id']] = dict(input=float(pricing['prompt']), output=float(pricing['completion']),
                    cache_read=float(pricing.get('input_cache_read', pricing['prompt'])))
        settings['pricing'] = prices
        executor.write_text(json.dumps(settings, indent=2) + '\n')
    run('systemctl', 'daemon-reload')
    run('systemctl', 'enable', '--now', 'vdc-agent-network.service')
    run('systemctl', 'enable', '--now', 'vdc-agents.service')
    run('systemctl', 'restart', 'vdc-agents.service')
    for _ in range(50):
        try:
            with urllib.request.urlopen('http://127.0.0.1:8740/healthz', timeout=1) as response:
                if response.status == 200:
                    break
        except OSError:
            time.sleep(0.2)
    else:
        raise SystemExit('installed service did not become healthy; inspect journalctl -u vdc-agents')
    run('systemctl', 'enable', '--now', 'vdc-agent-executor.service')
    run('systemctl', 'restart', 'vdc-agent-executor.service')
    run('systemctl', 'enable', '--now', 'vdc-agent-runtime-validation.timer')
    print('Installed agent control service; existing dispatch settings and credentials preserved.')


if __name__ == '__main__':
    main()
