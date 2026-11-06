#!/usr/bin/env python3
"""Create independent Hermes profiles and register the eight engineering roles.

No inference runs here. Only the Nous provider auth is provisioned, never the
operator's other credentials, channels, plugins or semantic-router settings.
"""
import argparse
import json
import os
from pathlib import Path
import subprocess
import urllib.request

import yaml


TEAMS = {
    'virtualization': 'Proxmox and KubeVirt virtual machine lifecycle',
    'compute': 'Compute capacity, GPUs and inference workloads',
    'kubernetes': 'Kubernetes services, operators and workloads',
    'slurm': 'Slinky, Slurm queues and workload scheduling',
    'networking': 'Fabrics, routing, connectivity and network automation',
    'baremetal': 'Redfish, provisioning and host lifecycle',
    'monitoring': 'Monitoring, health, incidents, dashboards and evidence',
    'go': 'Go automation, shared tooling and agent platform development',
}
MODEL = 'deepseek/deepseek-v4.1-flash-1017'


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--root-home', default='/root/.hermes')
    parser.add_argument('--state-dir', default='/srv/vdc/agents')
    args = parser.parse_args()
    home = Path(args.root_home)
    auth = json.loads((home / 'auth.json').read_text())
    if 'nous' not in auth.get('providers', {}):
        raise SystemExit('existing Nous authentication is required')
    base_auth = {k: auth[k] for k in ('version', 'updated_at') if k in auth}
    base_auth.update(providers={'nous': auth['providers']['nous']}, active_provider='nous')
    pools = auth.get('credential_pool')
    if isinstance(pools, dict) and 'nous' in pools:
        base_auth['credential_pool'] = {'nous': pools['nous']}
    client = json.loads(Path('/etc/vdc-agents/operator.json').read_text())
    token = Path(client['token_file']).read_text().strip()
    for team, description in TEAMS.items():
        target = Path(args.state_dir) / 'profiles' / ('vdc-' + team)
        link = home / 'profiles' / ('vdc-' + team)
        if not target.exists():
            if link.exists():
                raise SystemExit(f'existing unmanaged profile: {link}')
            target.mkdir(mode=0o700, parents=True)
            (target / 'config.yaml').write_text(yaml.safe_dump({
                '_config_version': 12,
                'model': {'provider': 'nous', 'default': MODEL},
                'agent': {'max_turns': 60, 'run_budget_seconds': 1800},
                'terminal': {'backend': 'local'},
                'skills': {'external_dirs': []},
            }))
            (target / 'auth.json').write_text(json.dumps(base_auth))
            (target / 'auth.json').chmod(0o600)
            (target / 'SOUL.md').write_text(f'''# {team} engineering worker

Responsibility: {description}.

Implement only the approved task and specification revision in your task packet.
Work inside the assigned container/worktree. Never deploy to the shared lab,
merge a PR, alter approval policy, or use infrastructure/operator credentials.
Native Codex independently reviews your PR. Reply to concrete review findings
with fixes and evidence. Do not claim tests passed unless they ran successfully.
Do not spawn unmanaged agents. Native delegate_task is excluded until its
children can be registered and shown in Herdr by the control plane.
''')
        # Upgrade only our dedicated profile schema; preserve auth and conversation state.
        settings = yaml.safe_load((target / 'config.yaml').read_text())
        if settings.get('_config_version') != 12:
            settings['_config_version'] = 12
            (target / 'config.yaml').write_text(yaml.safe_dump(settings))
        link.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        if not link.exists():
            link.symlink_to(target, target_is_directory=True)
        agent = dict(id='engineer-' + team, team=team, runtime='hermes', model=MODEL,
                     status='registered', machine='r640', activity=description)
        req = urllib.request.Request(client['url'] + '/v1/agents',
            data=json.dumps(agent).encode(), headers={'Authorization': 'Bearer ' + token,
            'Content-Type': 'application/json'})
        with urllib.request.urlopen(req, timeout=10) as response:
            json.load(response)
        print('Registered:', team, '(profile prepared; no inference started)')
    supervisor = dict(id='supervisor', team='supervisor', runtime='codex',
                      model='gpt-6.1-sol', status='registered', machine='r640')
    req = urllib.request.Request(client['url'] + '/v1/agents', data=json.dumps(supervisor).encode(),
        headers={'Authorization': 'Bearer ' + token, 'Content-Type': 'application/json'})
    with urllib.request.urlopen(req, timeout=10) as response:
        json.load(response)
    print('Registered: native Codex supervisor (no review started)')


if __name__ == '__main__':
    main()
