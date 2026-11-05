#!/usr/bin/env python3
"""Render device configuration from the lab inventory.

The inventory is the source of truth, this directory's Jinja2 template is the only
place a line of device configuration is written, and the output is an artifact with an
input revision and a content hash. Three properties are deliberate:

  - Deterministic. The same inventory renders byte-identical artifacts, so a diff
    between two artifact trees is a diff of intent rather than of environment or
    time. Nothing here embeds a timestamp: the input revision and its hash are the
    provenance.
  - Validated first. An address plan is only a plan if a mistake in it fails before
    anything reaches a device, so the address plan, the per-device addresses, the
    neighbor addresses and the peer relationships are all checked first and every
    problem is reported at once.
  - Comparable with the device. The rendered configuration is the intended state,
    and it is compared with the running configuration through the device's own
    significance rule (`vdc drift check`), which is what proves the template
    reproduces the fabric instead of merely looking plausible.

Usage:
  render.py --inventory inventory/fabric-a.yaml --out artifacts
  render.py --inventory inventory/fabric-a.yaml --out artifacts --check      # exit 2 if stale
  render.py --inventory inventory/fabric-a.yaml --intended-dir /srv/vdc/intended --install
"""

from __future__ import annotations

import argparse
import difflib
import hashlib
import ipaddress
import json
import pathlib
import subprocess
import sys
from typing import cast

try:
    import yaml
    from jinja2 import Environment, FileSystemLoader, StrictUndefined
except ImportError as exc:  # pragma: no cover - environment problem, not logic
    sys.exit(
        f"missing dependency: {exc}. Run this with the netlab virtualenv's python:\n"
        "  /root/.venvs/netlab/bin/python network/ansible/render.py ..."
    )

TEMPLATE_DIR = pathlib.Path(__file__).resolve().parent / "templates"
TEMPLATE = "frr.conf.j2"
MANIFEST = "manifest.json"
LASTMOD = ".lastmod"

EXIT_OK = 0
EXIT_STALE = 2
EXIT_INVALID = 3

VALID_MASKS = (30, 31, 32)


def die_invalid(errors: list[str]) -> None:
    print("inventory is not valid; nothing was rendered:", file=sys.stderr)
    for e in errors:
        print(f"  - {e}", file=sys.stderr)
    sys.exit(EXIT_INVALID)


def as_network(value, field: str, errors: list[str]):
    try:
        net = ipaddress.ip_network(str(value), strict=False)
    except ValueError as exc:
        errors.append(f"{field}: {value!r} is not an address or prefix ({exc})")
        return None
    if net.version != 4:
        errors.append(f"{field}: {value!r} is IPv6; this fabric is IPv4")
        return None
    # The cast is for type checkers: ipaddress returns a union, and the version check above
    # is what makes it IPv4. This fabric is IPv4 by deliberately refusing anything else.
    return cast(ipaddress.IPv4Network, net)


def as_interface(value, field: str, errors: list[str]):
    try:
        addr = ipaddress.ip_interface(str(value))
    except ValueError as exc:
        errors.append(f"{field}: {value!r} is not an address with a mask ({exc})")
        return None
    if addr.version != 4:
        errors.append(f"{field}: {value!r} is IPv6; this fabric is IPv4")
        return None
    return cast(ipaddress.IPv4Interface, addr)


def validate(inv: dict) -> None:
    """Report every problem with the inventory at once, or return."""
    errors: list[str] = []

    for key in ("fabric", "pools", "nodes"):
        if key not in inv:
            errors.append(f"missing required top-level key {key!r}")
    if errors:
        die_invalid(errors)

    options = inv.get("options") or {}
    for key in (
        "ebgp_requires_policy",
        "default_ipv4_unicast",
        "show_hostname",
        "show_nexthop_hostname",
        "bestpath_as_path_multipath_relax",
    ):
        if key not in options:
            errors.append(f"options.{key} is not set; a fabric-wide decision that is not in the inventory is one nobody can review")

    pools: dict[str, ipaddress.IPv4Network] = {}
    for name, value in (inv.get("pools") or {}).items():
        net = as_network(value, f"pools.{name}", errors)
        if net is not None:
            pools[name] = net
    for required in ("management", "underlay", "loopback"):
        if required not in pools:
            errors.append(f"pools.{required} is missing; the renderer validates device addresses against it")
    names = sorted(pools)
    for i, a in enumerate(names):
        for b in names[i + 1:]:
            if pools[a].overlaps(pools[b]):
                errors.append(
                    f"pools.{a} ({pools[a]}) overlaps pools.{b} ({pools[b]}); "
                    "management, underlay and loopback are separate planes"
                )

    nodes = inv.get("nodes") or []
    if not nodes:
        errors.append("nodes is empty")
    seen: dict[str, dict] = {}
    by_name: dict[str, dict] = {}
    router_ids: dict[str, str] = {}
    asns: dict[int, str] = {}
    iface_addrs: dict[str, str] = {}

    for idx, node in enumerate(nodes):
        name = node.get("name")
        if not name:
            errors.append(f"nodes[{idx}]: missing name")
            continue
        by_name[name] = node
        where = f"node {name}"
        if name in seen:
            errors.append(f"{where}: duplicate node name")
        seen[name] = node

        for field in ("container", "role"):
            if not node.get(field):
                errors.append(f"{where}: missing {field}")

        asn = node.get("asn")
        if not isinstance(asn, int) or not 1 <= asn <= 4294967295:
            errors.append(f"{where}: asn {asn!r} is not a valid ASN")
        elif asn in asns:
            errors.append(
                f"{where}: asn {asn} is already used by {asns[asn]}; this fabric runs eBGP "
                "between its own devices, so each device needs its own ASN"
            )
        else:
            asns[asn] = name

        rid_raw = node.get("router_id")
        rid = as_interface(rid_raw, f"{where}.router_id", errors) if rid_raw else None
        if rid_raw and rid is not None and rid.network.prefixlen != 32:
            errors.append(f"{where}.router_id {rid_raw} must be a /32")
        if rid_raw in router_ids:
            errors.append(f"{where}: router_id {rid_raw} is already used by {router_ids[rid_raw]}")
        elif rid_raw:
            router_ids[rid_raw] = name
        if not rid_raw:
            errors.append(f"{where}: missing router_id")

        mgmt_raw = node.get("management_ipv4")
        mgmt = as_interface(mgmt_raw, f"{where}.management_ipv4", errors) if mgmt_raw else None
        if mgmt is None:
            errors.append(f"{where}: missing management_ipv4")
        elif "management" in pools and mgmt.network != pools["management"]:
            errors.append(f"{where}.management_ipv4 {mgmt} is not in pools.management {pools['management']}")

        lb = node.get("loopback") or {}
        lbif = as_interface(lb.get("ipv4"), f"{where}.loopback.ipv4", errors) if lb.get("ipv4") else None
        if lbif is None:
            errors.append(f"{where}: missing loopback.ipv4")
        else:
            if lbif.network.prefixlen != 32:
                errors.append(f"{where}.loopback.ipv4 {lbif} must be a /32")
            if not lb.get("interface"):
                errors.append(f"{where}: loopback.interface is missing")
            if "loopback" in pools and (lbif.network != pools["loopback"] and not lbif.ip in pools["loopback"]):
                errors.append(f"{where}.loopback.ipv4 {lbif.ip} is outside pools.loopback {pools['loopback']}")
            if rid is not None and lbif.ip != rid.ip:
                errors.append(f"{where}: router_id {rid.ip} is not the loopback address {lbif.ip}; the fabric originates its loopbacks")

        ifaces = node.get("interfaces") or []
        if not ifaces:
            errors.append(f"{where}: no interfaces declared")
        # The address ranges this device actually owns. A device's own addresses are its
        # loopback and its interfaces, and nothing else is a legitimate advertisement, so
        # this is collected here and used by the advertise check below.
        node_iface_nets: list = []
        for i, intf in enumerate(ifaces):
            f = f"{where}.interfaces[{i}]"
            if not intf.get("name"):
                errors.append(f"{f}: missing name")
            if not intf.get("description"):
                errors.append(f"{f}: missing description; an unlabelled link is an unlabelled link")
            if not intf.get("peer"):
                errors.append(f"{f}: missing peer")
            addr = as_interface(intf.get("ipv4"), f"{f}.ipv4", errors) if intf.get("ipv4") else None
            if addr is None:
                errors.append(f"{f}: missing ipv4")
                continue
            if addr.network.prefixlen not in VALID_MASKS:
                errors.append(f"{f}.ipv4 {addr} uses a /{addr.network.prefixlen}; point-to-point links are /30 or /31")
            node_iface_nets.append(addr.network)
            if "underlay" in pools and not addr.ip in pools["underlay"]:
                errors.append(f"{f}.ipv4 {addr.ip} is outside pools.underlay {pools['underlay']}")
            if str(addr) in iface_addrs:
                errors.append(f"{f}.ipv4 {addr} is already used by {iface_addrs[str(addr)]}")
            else:
                iface_addrs[str(addr)] = name

        advertise = node.get("advertise") or []
        if not advertise:
            errors.append(f"{where}: advertise is empty; the fabric would announce nothing")
        # The device may only advertise what it holds. Both halves are checked: the prefix
        # must be inside declared space at all, and it must be one of this device's own
        # networks (its loopback /32 or one of its interfaces). Advertising something a
        # device does not hold is how a blackhole gets published.
        owned = ([lbif.network] if lbif is not None else []) + list(node_iface_nets)
        for i, value in enumerate(advertise):
            net = as_network(value, f"{where}.advertise[{i}]", errors)
            if net is None:
                continue
            if pools and not any(net == p or net.subnet_of(p) for p in pools.values()):
                errors.append(
                    f"{where}.advertise[{i}] {net} is not inside any declared pool "
                    f"({', '.join(f'{k} {v}' for k, v in sorted(pools.items()))})"
                )
            if not any(net == o or net.subnet_of(o) for o in owned):
                errors.append(
                    f"{where}.advertise[{i}] is {net}, which this device does not own: its own "
                    f"addresses are {[str(o) for o in owned]}. Advertising what a device does not "
                    "hold is how a blackhole gets published"
                )

        peers = node.get("peers") or []
        if not peers:
            errors.append(f"{where}: no peers declared")
        for i, peer in enumerate(peers):
            f = f"{where}.peers[{i}]"
            paddr = as_interface(peer.get("address"), f"{f}.address", errors) if peer.get("address") else None
            if paddr is None:
                errors.append(f"{f}: missing address")
                continue
            if "underlay" in pools and not paddr.ip in pools["underlay"]:
                errors.append(f"{f}.address {paddr.ip} is outside pools.underlay {pools['underlay']}")
            if not peer.get("description"):
                errors.append(f"{f}: missing description")
            if not isinstance(peer.get("asn"), int):
                errors.append(f"{f}: asn {peer.get('asn')!r} is not a valid ASN")

    # Cross-checks that only make sense with every node in hand.
    for node in nodes:
        name = node.get("name")
        if not name:
            continue
        own = []
        for intf in node.get("interfaces") or []:
            if intf.get("ipv4"):
                own.append(ipaddress.ip_interface(intf["ipv4"]))
        for i, peer in enumerate(node.get("peers") or []):
            f = f"node {name}.peers[{i}]"
            if not peer.get("address"):
                continue
            paddr = ipaddress.ip_interface(peer["address"])
            other = None
            other_ips = []
            for cand in nodes:
                for intf in cand.get("interfaces") or []:
                    if not intf.get("ipv4"):
                        continue
                    caddr = ipaddress.ip_interface(intf["ipv4"])
                    if caddr.ip == paddr.ip:
                        other = cand
            if other is None:
                errors.append(f"{f}: neighbor {paddr.ip} is not any device's interface address in this inventory")
                continue
            if other.get("asn") != peer.get("asn"):
                errors.append(
                    f"{f}: says remote-as {peer.get('asn')} but the device holding {paddr.ip} "
                    f"({other.get('name')}) is AS {other.get('asn')}"
                )
            # The link must actually be a link: same subnet, and the peer must list us back.
            other_ifaces = [ipaddress.ip_interface(x["ipv4"]) for x in (other.get("interfaces") or []) if x.get("ipv4")]
            if not any(o.network == a.network for o in other_ifaces for a in own):
                errors.append(
                    f"{f}: neighbor {paddr.ip} and this device's interfaces "
                    f"{[str(a) for a in own]} are not addresses on the same subnet"
                )
            for oaddr in other_ifaces:
                if not any(back.get("address") == str(oaddr.ip) for back in (other.get("peers") or [])):
                    continue
            listed_back = {str(ipaddress.ip_interface(b["address"]).ip) for b in (other.get("peers") or []) if b.get("address")}
            if not any(str(a.ip) in listed_back for a in own):
                errors.append(f"{f}: {other.get('name')} does not list this device back; the fabric is a symmetric eBGP mesh")

    if errors:
        die_invalid(errors)


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha256_data(value) -> str:
    """The hash of what the inventory MEANS, not of how it is typed.

    Key order, indentation and comments are not data, so a file regenerated from the same source of truth
    hashes the same here while its bytes differ. Staleness is judged on this: the repo's fixture is
    hand-written and documented, and rewording a comment in it must not invalidate a rendered configuration
    that did not change.
    """
    canonical = json.dumps(value, sort_keys=True, separators=(",", ":"), default=str)
    return hashlib.sha256(canonical.encode()).hexdigest()


def git_revision(path: pathlib.Path) -> str:
    """The last commit that touched the inventory, or 'nogit' outside a repository."""
    try:
        out = subprocess.run(
            ["git", "-C", str(path.parent), "log", "-1", "--format=%h", "--", str(path)],
            capture_output=True, text=True, check=True,
        )
        return out.stdout.strip() or "nogit"
    except (subprocess.CalledProcessError, FileNotFoundError):
        return "nogit"


def build_env() -> Environment:
    return Environment(
        loader=FileSystemLoader(str(TEMPLATE_DIR)),
        undefined=StrictUndefined,
        trim_blocks=True,
        lstrip_blocks=True,
        keep_trailing_newline=True,
    )


def render_all(inv: dict) -> dict[str, str]:
    tpl = build_env().get_template(TEMPLATE)
    options = inv.get("options") or {}
    return {node["name"]: tpl.render(node=node, options=options, fabric=inv) for node in inv["nodes"]}


def main() -> int:
    ap = argparse.ArgumentParser(description="Render Fabric A configuration from the inventory.")
    ap.add_argument("--inventory", default="inventory/fabric-a.yaml")
    ap.add_argument("--out", default="artifacts", help="artifact directory")
    ap.add_argument("--check", action="store_true", help=f"do not write; exit {EXIT_STALE} if the artifacts are stale")
    ap.add_argument("--intended-dir", help="also render the intended state used by 'vdc drift check'")
    ap.add_argument("--install", action="store_true", help="with --intended-dir, actually write (default: dry run)")
    args = ap.parse_args()

    inv_path = pathlib.Path(args.inventory).resolve()
    raw = inv_path.read_bytes()
    inv = yaml.safe_load(raw)
    if not isinstance(inv, dict):
        die_invalid([f"{inv_path} does not contain a YAML mapping"])

    validate(inv)

    fabric = inv["fabric"]
    data_sha = sha256_data(inv)
    revision = f"{git_revision(inv_path)}+{data_sha[:12]}"
    rendered = render_all(inv)

    out_dir = pathlib.Path(args.out) / fabric
    status = EXIT_OK
    entries = []
    stale: list[tuple[str, str]] = []

    for name in sorted(rendered):
        text = rendered[name]
        path = out_dir / f"{name}.conf"
        # The manifest records the artifact's path *within* the artifact tree, not
        # wherever this run happened to write it: an absolute path made two renders
        # into different directories produce different manifests, which breaks the
        # determinism this whole pipeline is built on.
        entries.append({"device": name, "path": f"{fabric}/{name}.conf", "sha256": sha256_bytes(text.encode())})
        current = path.read_text() if path.exists() else None
        if current == text:
            print(f"{name}: artifact up to date ({path})")
            continue
        if current is None:
            print(f"{name}: artifact missing ({path})")
        else:
            print(f"{name}: artifact is stale ({path})")
            for line in list(difflib.unified_diff(current.splitlines(), text.splitlines(), "on disk", "rendered", lineterm=""))[:20]:
                print(f"    {line}")
        if args.check:
            status = EXIT_STALE
        else:
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(text)

    manifest = {
        "fabric": fabric,
        "revision": revision,
        # The path as the caller wrote it, not as resolved on this host: an absolute
        # path would make the manifest environment-specific and break the determinism
        # the artifact tree is supposed to have.
        # Two hashes, because they answer different questions. sha256 is the reviewed BYTES, which is what the
        # deploy path pins. data_sha256 is what the inventory MEANS, which is what staleness is judged on: a
        # hand-written file with different comments describes the same fabric.
        "inventory": {"path": args.inventory, "sha256": sha256_bytes(raw), "data_sha256": data_sha},
        "artifacts": entries,
    }
    manifest_text = json.dumps(manifest, indent=2, sort_keys=True) + "\n"
    manifest_path = out_dir / MANIFEST
    current_manifest = manifest_path.read_text() if manifest_path.exists() else None

    # The verdict is about meaning. If the data hash is unchanged, a different recorded bytes hash (and with
    # it the revision, which is derived from the data hash and so only moves when the data does) is not
    # staleness: the manifest needs its byte record brought up to date. A data change is stale as before.
    needs_refresh = False
    if current_manifest is not None:
        try:
            current = json.loads(current_manifest)
        except ValueError:
            current = None
        if current and current.get("inventory", {}).get("data_sha256") == data_sha:
            normalised = json.loads(manifest_text)
            normalised["inventory"]["sha256"] = current["inventory"].get("sha256")
            normalised["revision"] = current.get("revision")
            if json.dumps(normalised, indent=2, sort_keys=True) + "\n" == current_manifest:
                needs_refresh = True

    if current_manifest != manifest_text and not needs_refresh:
        if args.check:
            status = EXIT_STALE
            print(f"manifest is stale ({manifest_path})")
        else:
            manifest_path.parent.mkdir(parents=True, exist_ok=True)
            manifest_path.write_text(manifest_text)
            print(f"manifest written ({manifest_path}, revision {revision})")
            # Touching a last-modification marker keeps make-style callers honest without
            # putting a timestamp inside any artifact (that would break determinism).
            (out_dir / LASTMOD).touch()
    elif needs_refresh and not args.check:
        manifest_path.write_text(manifest_text)
        print(f"manifest refreshed ({manifest_path}): the inventory's bytes changed, its data did not")
        (out_dir / LASTMOD).touch()
    elif needs_refresh:
        print(f"manifest needs refreshing ({manifest_path}): the inventory's bytes changed, its data did not")

    if args.intended_dir:
        intended = pathlib.Path(args.intended_dir)
        for name in sorted(rendered):
            target = intended / f"{name}.conf"
            text = rendered[name]
            current = target.read_text() if target.exists() else None
            if current == text:
                print(f"{name}: intended state already matches ({target})")
                continue
            if args.install:
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_text(text)
                print(f"{name}: intended state updated ({target})")
            else:
                print(f"{name}: intended state WOULD change ({target}); pass --install to write it")
                old = (current or "").splitlines()
                for line in list(difflib.unified_diff(old, text.splitlines(), "current", "rendered", lineterm=""))[:20]:
                    print(f"    {line}")

    return status


if __name__ == "__main__":
    sys.exit(main())
