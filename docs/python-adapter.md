# The Python device adapter

`network/ansible/device_ops.py` is the Python side of the lab's device operations: it owns the SSH
transport and everything that comes back over it. It exists because the job is a Go workflow plus a
Python device adapter, and because a read path that needs a Go process in it is not a read path.

```bash
PY=/root/.venvs/netlab/bin/python
$PY network/ansible/device_ops.py read     --device s1 --command "show bgp summary"
$PY network/ansible/device_ops.py snapshot --device s1 --out /tmp/s1.conf
$PY network/ansible/device_ops.py sessions --device s1
$PY network/ansible/device_ops.py verify   --device s1 --intended /srv/vdc/intended/s1.conf
$PY network/ansible/device_ops.py session  --device s1 --intended /srv/vdc/intended/s1.conf
$PY network/ansible/device_ops.py apply    --device s1 --intended /srv/vdc/intended/s1.conf
$PY network/ansible/device_ops.py restore  --device s1 --snapshot /tmp/s1.conf
make verify-python     # the whole proof: 10 checks, including the cross-implementation ones
```

Exit codes are the Go CLI's convention: `0` ok, `1` error, `2` verification failed.

## What it owns, and what it deliberately does not

| Owned by Python | Owned by Go |
|---|---|
| the SSH session (Netmiko), reading a device, snapshots | the transform from intended configuration to a vtysh session |
| parsing `show bgp summary` into structured output | which lines are significant, what must be taken away, in which block a removal goes |
| comparing a device against an intended configuration | how the session is opened and closed |
| applying a plan, then re-reading to prove it took effect | rollouts, retries, rollback, workflows, events |

The adapter asks for the plan (`vdc session`) instead of deriving it, and that is a measured
decision: on this fabric `vtysh -f` reports success and changes nothing, so a second implementation
of the transform would eventually build a session that looks right and does nothing, silently.

The comparison rule *is* implemented twice, for one reason: the adapter must be able to judge a
device over SSH without a Go process in the path. That duplication is policed rather than
forgiven: `bin/verify-python-adapter.sh` runs both implementations over the same devices and fails
if their difference lists differ, including the FRR-boilerplate case, and it requires the lists to
be non-empty so a comparison of nothing cannot pass.

## The SSH foundation

The fabric is reachable over SSH because of one netlab template, not because of hand-typed
commands:

- netlab's SONiC container bootstrap (`netsim/ansible/templates/initial/sonic-clab.j2`) creates the
  `admin` user, sets its password to `ansible_ssh_pass` (the lab declares the SONiC image default),
  writes a sudoers rule *only if sudo exists*, and starts sshd. On docker-sonic-vs sudo does not
  exist, and admin is not in the FRR groups, so login works and `vtysh` does not:
  `% Can't open configuration file /etc/frr/vtysh.conf due to 'Permission denied'` and
  `Exiting: failed to connect to any daemons. Hint: ... try running me as a privileged user!`
- `network/netlab/operator-ssh.j2` adds `frrvty` (the group on the daemon sockets, without which
  vtysh cannot answer at all) and `frr` (so the permission warnings stop polluting every response).
- Apply it with `netlab config operator-ssh` from `network/netlab`. Measured: `netlab initial`
  skips the config stage on an already-deployed lab, so `make netlab-up` runs the explicit command
  after it, and a redeploy therefore leaves the operator path working.

Credentials: the password comes from `VDC_SSH_PASSWORD`, or from the lab's own generated netlab
state (`network/netlab/group_vars/sonic/topology.json`, which is not tracked). Nothing is hardcoded
and no secret is in this repository.

## Transport facts worth knowing

- The SONiC container's SSH session lands in **bash**, so the Netmiko device type is `linux`.
  There is no cliconf plugin for docker-sonic-vs: the only SONiC cliconf shipped with Ansible
  targets Dell's licensed management framework, and netlab's own comments record the same
  conclusion for the device it drives with `docker exec`.
- Commands go through `vtysh -c ... -c ...`, the same shape the Go driver uses, so the two paths
  cannot diverge in *what* a session is.
- Writes run with Netmiko's echo verification disabled, because a plan is one shell line tens of
  commands long and the echo wraps: measured, a ReadTimeout on a 25-command session that had been
  applied. What proves an apply here is the re-read and comparison afterwards, not the echo.
- No structured API is used. This image offers the CLI and the Redis databases; gNMI/NETCONF/REST
  are not part of it, so "prefer supported structured APIs" resolves to the CLI here. The plan's
  Batfish and pyATS items remain unimplemented and are not claimed.

## Limits

- One device kind (SONiC/FRR), one fabric, IPv4.
- The BGP summary parser understands FRR's output format; a different platform would need its own.
- SSH as the transport means the adapter depends on the operator account existing, which is why the
  netlab step above is part of the deploy rather than a convenience.
