"""Rebuild the fabric inventory from NetBox, so the source of truth can drive the change engine.

Runs inside the NetBox container (it needs the API on localhost and the token from /tmp/token.txt),
and prints one JSON document on stdout:

    {"inventory_text": "<the inventory as text>", "sha256": "<hash of that text>", "snapshot": {...}}

`inventory_text` is written verbatim to a file by bin/netbox-inventory.sh, which then checks that the
file's hash matches `sha256` in the same document. That makes the reader self-verifying: the snapshot
cannot describe an inventory that was not the one written.

What comes from where:

    fabric, provider, management, options   the fabric-wide config context
    asn, role, container, router_id         the device's local config context
    name, management_ipv4 (oob_ip)          the device
    loopback                                the interface of type "virtual"
    interfaces, addresses                   the interfaces and the addresses attached to them
    peers, peer addresses                   the cable between the two interfaces
    pools                                   the prefixes, named by their description

It refuses rather than guessing. NetBox is a database, and a database with a missing field produces
an inventory that renders and then configures a device wrongly; so every required value is looked for
and its absence is an error naming the device and the field.
"""

import hashlib
import json
import os
import sys
import urllib.error
import urllib.request

BASE = "http://127.0.0.1:8080"
REQUIRED_FABRIC_KEYS = ("fabric", "provider", "management", "options")
REQUIRED_DEVICE_KEYS = ("asn", "role", "container", "router_id")


def device_facts(device):
    """The per-device facts, out of the device's custom fields.

    NetBox's model layer exposes `custom_fields` as a list and the API exposes it as a dict of
    name -> value, so this accepts both rather than assuming the one it was written against.
    """
    custom = device.get("custom_fields") or {}
    if isinstance(custom, dict):
        return custom.get("fabric_facts") or {}
    for entry in custom:
        if isinstance(entry, dict) and entry.get("name") == "fabric_facts":
            return entry.get("value") or {}
    return {}


def token():
    if os.environ.get("TOKEN"):
        return os.environ["TOKEN"].strip()
    with open("/tmp/token.txt") as fh:
        return fh.read().strip()


def get(path, tok):
    req = urllib.request.Request(BASE + path, headers={"Authorization": "Bearer " + tok})
    with urllib.request.urlopen(req, timeout=30) as resp:
        return json.load(resp)


def main():
    tok = token()
    problems = []

    devices = get("/api/dcim/devices/?render_context=true&limit=0", tok)["results"]
    if not devices:
        print("netbox holds no devices; seed it first (bin/deploy-netbox.sh --seed)", file=sys.stderr)
        return 1

    # Fabric-wide facts: taken from the first device that has them, and required to be identical
    # everywhere. A config context that says one thing on s1 and another on s2 is a fault to report,
    # not something to average away.
    fabric_facts = None
    for dev in devices:
        ctx = {k: v for k, v in (dev.get("config_context") or {}).items() if k in REQUIRED_FABRIC_KEYS}
        if not ctx:
            continue
        if fabric_facts is None:
            fabric_facts = ctx
        elif ctx != fabric_facts:
            problems.append(f"config context differs between devices ({dev['name']} disagrees)")
    if not fabric_facts:
        print("no fabric-wide config context: expected a context carrying "
              f"{REQUIRED_FABRIC_KEYS}", file=sys.stderr)
        return 1
    for key in REQUIRED_FABRIC_KEYS:
        if not fabric_facts.get(key):
            print(f"config context is missing '{key}'", file=sys.stderr)
            return 1

    # Pools, named by their prefix description ("fabric-a <key> pool").
    pools = {}
    for prefix in get("/api/ipam/prefixes/?limit=0", tok)["results"]:
        words = (prefix.get("description") or "").split()
        if len(words) >= 2 and words[-1] == "pool":
            pools[words[-2]] = prefix["prefix"]
    for key in ("management", "underlay", "loopback"):
        if key not in pools:
            problems.append(f"no prefix described as '{fabric_facts['fabric']} {key} pool'")

    # Interfaces, their addresses, and the cable that joins them.
    interfaces = {}
    addresses = {}
    for dev in devices:
        for iface in get(f"/api/dcim/interfaces/?device_id={dev['id']}&limit=0", tok)["results"]:
            interfaces[iface["id"]] = {"device": dev["name"], "name": iface["name"],
                                       "type": iface["type"]["value"], "description": iface.get("description", ""),
                                       "mgmt_only": iface.get("mgmt_only")}
            ips = get(f"/api/ipam/ip-addresses/?interface_id={iface['id']}&limit=0", tok)["results"]
            if len(ips) > 1:
                problems.append(f"{dev['name']}:{iface['name']} has {len(ips)} addresses; the inventory models one")
            if ips:
                addresses[iface["id"]] = ips[0]["address"]

    peers_by_iface = {}
    for cable in get("/api/dcim/cables/?limit=0", tok)["results"]:
        ends = [t for t in cable.get("a_terminations", [])] + [t for t in cable.get("b_terminations", [])]
        if len(ends) != 2:
            problems.append(f"cable {cable.get('id')} does not have exactly two terminations")
            continue
        first, second = ends
        peers_by_iface[first["object_id"]] = second["object_id"]
        peers_by_iface[second["object_id"]] = first["object_id"]

    nodes = []
    for dev in sorted(devices, key=lambda d: d["name"]):
        # The per-device facts come from the JSON custom field; the fabric-wide ones from the config
        # context. Two different mechanisms because NetBox has two different mechanisms: one for facts
        # about a device, one for facts about the fabric.
        ctx = dict(dev.get("config_context") or {})
        ctx.update(device_facts(dev))
        for key in REQUIRED_DEVICE_KEYS:
            if ctx.get(key) in (None, ""):
                problems.append(f"{dev['name']} has no '{key}' in its fabric_facts custom field")
        if not dev.get("oob_ip"):
            problems.append(f"{dev['name']} has no out-of-band address (the management address)")
        mine = [i for i in interfaces.values() if i["device"] == dev["name"]]
        loops = [i for i in mine if i["type"] == "virtual"]
        # A management-only port is not a fabric port: it carries the out-of-band address and nothing
        # else, so counting it would invent a peer for it.
        ports = sorted([i for i in mine if i["type"] != "virtual" and not i.get("mgmt_only")],
                       key=lambda i: i["name"])
        if len(loops) != 1:
            problems.append(f"{dev['name']} has {len(loops)} virtual interfaces; expected exactly one loopback")
            continue
        loop = loops[0]
        loop_id = next(k for k, v in interfaces.items() if v is loop)
        if loop_id not in addresses:
            problems.append(f"{dev['name']} loopback has no address")
        node_interfaces = []
        node_peers = []
        for port in ports:
            port_id = next(k for k, v in interfaces.items() if v is port)
            if port_id not in addresses:
                problems.append(f"{dev['name']}:{port['name']} has no address")
                continue
            entry = {"name": port["name"], "ipv4": addresses[port_id],
                     "description": port["description"]}
            peer_id = peers_by_iface.get(port_id)
            if peer_id is None:
                problems.append(f"{dev['name']}:{port['name']} is not cabled to anything")
            else:
                peer = interfaces[peer_id]
                if peer_id not in addresses:
                    problems.append(f"{dev['name']}:{port['name']} is cabled to an interface with no address")
                peer_dev = next(d for d in devices if d["name"] == peer["device"])
                peer_ctx = dict(peer_dev.get("config_context") or {})
                peer_ctx.update(device_facts(peer_dev))
                entry["peer"] = peer["device"]
                node_peers.append({
                    "address": addresses[peer_id].split("/")[0],
                    "asn": peer_ctx.get("asn"),
                    "description": peer["device"],
                })
            node_interfaces.append(entry)
        node = {
            "name": dev["name"],
            "container": ctx.get("container"),
            "role": ctx.get("role"),
            "asn": ctx.get("asn"),
            "router_id": ctx.get("router_id"),
            "management_ipv4": (dev.get("oob_ip") or {}).get("address"),
            "loopback": {"interface": loop["name"], "ipv4": addresses.get(loop_id)},
            "interfaces": node_interfaces,
            # The advertised prefixes are authored data: what the device says about itself is a policy
            # decision, so it comes from the source of truth rather than being inferred from the
            # loopback. Falling back to the loopback keeps an inventory without it valid.
            "advertise": ctx.get("advertise") or [addresses.get(loop_id)],
            "peers": node_peers,
        }
        nodes.append(node)

    if problems:
        print("the source of truth is incomplete; refusing to emit an inventory that renders and then "
              "configures a device wrongly:", file=sys.stderr)
        for problem in problems:
            print(f"  - {problem}", file=sys.stderr)
        return 1

    inventory = {
        "fabric": fabric_facts["fabric"],
        "provider": fabric_facts["provider"],
        "management": fabric_facts["management"],
        "pools": dict(sorted(pools.items())),
        "options": fabric_facts["options"],
        "nodes": nodes,
    }
    text = json.dumps(inventory, indent=2, sort_keys=False) + "\n"

    # The snapshot: what was read, when, and the newest change NetBox knows about. This is the "input
    # revision" a review points at, in the same spirit as the git revision the renderer records.
    stamps = [d["last_updated"] for d in devices]
    snapshot = {
        "source": "netbox",
        "api": BASE,
        # No fetch timestamp: this file is committed, and a snapshot that records the clock turns every
        # re-read into a diff even when nothing changed. `newest_object_change` says when the data last
        # moved, and the revision already identifies this content.
        "counts": {
            "devices": len(devices),
            "interfaces": len(interfaces),
            "addresses": len(addresses),
            "pools": len(pools),
            "cables": len(peers_by_iface) // 2,
        },
        "newest_object_change": max(stamps),
        "inventory_sha256": hashlib.sha256(text.encode()).hexdigest(),
        "revision": f"netbox/{max(stamps).replace(':', '').replace('-', '')[:15]}+"
                    f"{hashlib.sha256(text.encode()).hexdigest()[:12]}",
    }

    print(json.dumps({"inventory_text": text, "sha256": snapshot["inventory_sha256"],
                      "snapshot": snapshot}))
    return 0


if __name__ == "__main__":
    sys.exit(main())
