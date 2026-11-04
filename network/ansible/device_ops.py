#!/usr/bin/env python3
"""Device operations over SSH -- the Python side of the device adapter.

What this owns: the SSH transport (Netmiko), reading a device, taking a snapshot, parsing what
comes back, comparing a device against an intended configuration, applying a plan, and verifying
that the apply took effect.

What this deliberately does NOT own: the transform from "intended configuration" to a vtysh
session -- which lines matter, what must be taken away, in which block a removal is issued, how the
session is opened and closed. That lives once, in the Go driver, and this adapter asks for it with
`vdc session`. The reason is measured, not stylistic: on this fabric `vtysh -f` reports success and
changes nothing, so a second implementation of the transform would eventually produce a session that
looks right and does nothing, and nothing would tell you.

The significance rule used for comparison IS implemented here as well, for one reason: the adapter
has to be able to judge a device over SSH without a Go process in the path. That duplication is
policed by bin/verify-python-adapter.sh, which runs both implementations over the same
configurations -- including the FRR-boilerplate case -- and fails if their verdicts differ.

Usage:
  device_ops.py read     --device s1 --command "show bgp summary"
  device_ops.py snapshot --device s1 [--out FILE]
  device_ops.py sessions --device s1
  device_ops.py verify   --device s1 --intended FILE
  device_ops.py session  --device s1 --intended FILE [--current FILE]
  device_ops.py apply    --device s1 --intended FILE
  device_ops.py restore  --device s1 --snapshot FILE

Exit codes: 0 ok, 1 error, 2 verification failed (same convention as the Go CLI).
"""

from __future__ import annotations

import argparse
import json
import os
import pathlib
import re
import shlex
import subprocess
import sys

try:
    import netmiko
    import yaml
except ImportError as exc:  # pragma: no cover - environment problem, not logic
    sys.exit(
        f"missing dependency: {exc}. Run this with the lab virtualenv's python:\n"
        "  /root/.venvs/netlab/bin/python network/ansible/device_ops.py ..."
    )

EXIT_OK = 0
EXIT_ERROR = 1
EXIT_VERIFY = 2

REPO = pathlib.Path(__file__).resolve().parent.parent.parent
VDC = REPO / "bin" / "vdc"

# FRR's own header and scope lines: properties of the installed build, not configuration this
# repository manages. Kept in step with internal/devices (see the module docstring).
FRR_OWNED = (
    "frr version ",
    "frr defaults ",
    "zebra nexthop-group keep ",
    "service integrated-vtysh-config",
    "ip nht resolve-via-default",
    "ipv6 nht resolve-via-default",
)

# A `show bgp summary` peer line: FRR prints `peer(addr)` when hostnames are shown.
PEER = re.compile(r"^(?P<peer>[A-Za-z0-9_.:-]+)(?:\((?P<addr>[^)]+)\))?\s+(?P<rest>.*)$")


# ---------------------------------------------------------------- inventory and credentials


def load_nodes(path: str) -> dict:
    inv = yaml.safe_load(pathlib.Path(path).read_text())
    nodes = {}
    for n in inv.get("nodes", []):
        if "management_ipv4" not in n:
            continue
        nodes[n["name"]] = {"name": n["name"], "host": str(n["management_ipv4"]).split("/")[0]}
    return nodes


def password() -> str:
    """The operator password, from the environment or from the lab's own netlab state.

    Not hardcoded on purpose. netlab's SONiC container bootstrap sets this password itself
    (`echo 'admin:{{ ansible_ssh_pass }}' | chpasswd`), so the lab's generated inventory is the
    authority; for any other device, VDC_SSH_PASSWORD is.
    """
    env = os.environ.get("VDC_SSH_PASSWORD")
    if env:
        return env
    generated = REPO / "network" / "netlab" / "group_vars" / "sonic" / "topology.json"
    if generated.exists():
        try:
            return json.loads(generated.read_text()).get("ansible_ssh_pass", "")
        except json.JSONDecodeError:
            pass
    sys.exit("no SSH password: set VDC_SSH_PASSWORD, or run this in a lab whose netlab state exists")


def connect(node: dict):
    return netmiko.ConnectHandler(
        device_type="linux",  # the transport is a bash shell; vtysh is a command, not a cli plugin
        host=node["host"],
        username=os.environ.get("VDC_SSH_USER", "admin"),
        password=password(),
        conn_timeout=20,
        fast_cli=False,
    )


def vtysh(conn, commands: list[str], verify_echo: bool = True) -> str:
    """Run vtysh with ordered -c arguments, the same shape the Go driver uses.

    verify_echo is disabled for applying a plan, and that is a deliberate trade rather than a
    workaround: a plan is one shell line tens of commands long, so the echo comes back wrapped and
    Netmiko's echo check can never match it (measured: ReadTimeout on a 25-command session that had
    in fact been applied). The echo is not the evidence here anyway -- `apply` re-reads the running
    configuration afterwards and compares it with the intended file, which is a much stronger check
    than "the terminal repeated what I typed".
    """
    line = "vtysh " + " ".join(f"-c {shlex.quote(c)}" for c in commands)
    if verify_echo:
        return conn.send_command(line)
    return conn.send_command(line, cmd_verify=False, read_timeout=90)


# ----------------------------------------------------------------------------- comparison


def strip_banner(cfg: str) -> str:
    lines = cfg.replace("\r\n", "\n").split("\n")
    for i, l in enumerate(lines):
        if l.strip().startswith("Current configuration"):
            lines = lines[i + 1:]
            break
    while lines and not lines[0].strip():
        lines = lines[1:]
    return "\n".join(lines)


def significant_lines(cfg: str) -> list[str]:
    out = []
    for line in strip_banner(cfg).split("\n"):
        t = line.strip()
        if t in ("", "!", "end") or t.startswith(FRR_OWNED):
            continue
        out.append(t)
    return out


def differences(intended: str, running: str) -> list[str]:
    want, got = set(significant_lines(intended)), set(significant_lines(running))
    out = [f"missing: {l}" for l in sorted(want - got)]
    out += [f"unexpected: {l}" for l in sorted(got - want)]
    return out


def session_plan(device: str, intended: str, current: str | None = None) -> list[str]:
    """The command list from the Go driver -- one implementation of the transform."""
    cmd = [str(VDC), "session", "--device", device, "--intended", intended]
    if current:
        cmd += ["--current", current]
    res = subprocess.run(cmd, capture_output=True, text=True)
    if res.returncode != 0:
        sys.exit(f"could not plan the session: {res.stderr.strip() or res.stdout.strip()}")
    return res.stdout.splitlines()


# -------------------------------------------------------------------------------- commands


def cmd_read(args) -> int:
    node = node_for(args)
    with connect(node) as conn:
        print(vtysh(conn, [args.command]), end="")
    return EXIT_OK


def cmd_snapshot(args) -> int:
    node = node_for(args)
    with connect(node) as conn:
        cfg = vtysh(conn, ["show running-config"])
    if args.out:
        pathlib.Path(args.out).write_text(cfg)
        print(f"{node['name']}: {len(significant_lines(cfg))} significant lines -> {args.out}")
    else:
        print(cfg, end="")
    return EXIT_OK


def cmd_sessions(args) -> int:
    """Parse `show bgp summary` into the same shape the Go driver reports."""
    node = node_for(args)
    with connect(node) as conn:
        out = vtysh(conn, ["show bgp summary"])
    states = {"Idle", "Connect", "Active", "OpenSent", "OpenConfirm", "Established", "Clearing", "Deleted"}
    peers = []
    for line in out.splitlines():
        line = line.rstrip()
        stripped = line.strip()
        if not stripped or stripped.startswith(("Neighbor", "BGP", "IPv4", "Total", "Local", "-", "%")):
            continue
        m = PEER.match(stripped)
        if not m:
            continue
        fields = m.group("rest").split()
        # A peer line is `<name>(<addr>) <V> <AS> <msgRcvd> ...`; the summary block above it also
        # has lines with a leading word, so require the numeric V column and enough fields. Without
        # this the parser cheerfully reports "RIB entries 3, using 384 bytes of memory" as a peer.
        if len(fields) < 6 or not fields[0].isdigit():
            continue
        state = next((f for f in fields if f in states), None)
        if state is None:
            # FRR prints the received prefix count in the State/PfxRcd column once the session
            # is up, so a line without a state word is an established session.
            state = "Established"
        peers.append({"peer": m.group("peer"), "address": m.group("addr"), "state": state, "raw": stripped})
    print(json.dumps({"device": node["name"], "sessions": peers}, indent=2))
    return EXIT_OK


def cmd_session(args) -> int:
    for c in session_plan(args.device, args.intended, args.current):
        print(c)
    return EXIT_OK


def cmd_verify(args) -> int:
    node = node_for(args)
    with connect(node) as conn:
        running = vtysh(conn, ["show running-config"])
    intended = pathlib.Path(args.intended).read_text()
    diffs = differences(intended, running)
    if args.json:
        print(json.dumps({"device": node["name"], "differences": diffs}, indent=2))
    elif not diffs:
        print(f"{node['name']}: no drift, the device matches {args.intended}")
    else:
        print(f"{node['name']} drifted:")
        for d in diffs:
            print(f"  {d}")
    return EXIT_VERIFY if diffs else EXIT_OK


def cmd_apply(args) -> int:
    """Apply a plan over SSH, then re-read and prove the device is at that configuration.

    The re-read is the point: on this fabric `vtysh -f` reported success while changing nothing,
    so "the command was accepted" is not evidence that anything happened.
    """
    node = node_for(args)
    plan = session_plan(args.device, args.intended)
    with connect(node) as conn:
        out = vtysh(conn, plan, verify_echo=False)
        running = vtysh(conn, ["show running-config"])
    diffs = differences(pathlib.Path(args.intended).read_text(), running)
    noisy = [l for l in out.splitlines() if l.strip() and not l.startswith(" ")]
    if noisy:
        print(f"{node['name']}: device said:\n  " + "\n  ".join(noisy[:5]))
    if diffs:
        print(f"{node['name']}: applied {len(plan)} command(s) but the device does not match:")
        for d in diffs:
            print(f"  {d}")
        return EXIT_VERIFY
    print(f"{node['name']}: applied {len(plan)} command(s); the device now matches {args.intended}")
    return EXIT_OK


def cmd_restore(args) -> int:
    """Bring a device back to a saved snapshot (the same path as apply, different target)."""
    args.intended = args.snapshot
    return cmd_apply(args)


def node_for(args) -> dict:
    nodes = load_nodes(args.inventory)
    if args.device not in nodes:
        sys.exit(f"device {args.device!r} has no management address in {args.inventory}")
    return nodes[args.device]


def main() -> int:
    ap = argparse.ArgumentParser(description="Device operations over SSH (Netmiko).")
    ap.add_argument("--inventory", default=str(REPO / "inventory" / "fabric-a.yaml"))
    sub = ap.add_subparsers(dest="cmd", required=True)

    p = sub.add_parser("read"); p.add_argument("--device", required=True); p.add_argument("--command", required=True)
    p.set_defaults(func=cmd_read)

    p = sub.add_parser("snapshot"); p.add_argument("--device", required=True); p.add_argument("--out")
    p.set_defaults(func=cmd_snapshot)

    p = sub.add_parser("sessions"); p.add_argument("--device", required=True)
    p.set_defaults(func=cmd_sessions)

    p = sub.add_parser("session"); p.add_argument("--device", required=True)
    p.add_argument("--intended", required=True); p.add_argument("--current")
    p.set_defaults(func=cmd_session)

    p = sub.add_parser("verify"); p.add_argument("--device", required=True)
    p.add_argument("--intended", required=True); p.add_argument("--json", action="store_true")
    p.set_defaults(func=cmd_verify)

    p = sub.add_parser("apply"); p.add_argument("--device", required=True); p.add_argument("--intended", required=True)
    p.set_defaults(func=cmd_apply)

    p = sub.add_parser("restore"); p.add_argument("--device", required=True); p.add_argument("--snapshot", required=True)
    p.set_defaults(func=cmd_restore)

    args = ap.parse_args()
    return args.func(args)


if __name__ == "__main__":
    sys.exit(main())
