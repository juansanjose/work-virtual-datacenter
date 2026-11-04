"""Rebuild the fabric inventory from Nautobot, for comparison with the NetBox profile.

The same output contract as platform/netbox/to_inventory.py, so the two can be compared field for
field: one JSON document on stdout with `inventory_text`, the hash of that text, and a snapshot.

The two profiles express the same facts differently, and this reader is where that is normalised:

    fabric-wide facts     Nautobot has no site m2m on a ConfigContext (its ConfigContext needs a
                          generic `owner`), so they live in a JSON custom field on the location
    per-device facts      Nautobot has real per-device local config context data (NetBox 4.7 does not)
    management address    Nautobot has no out-of-band address field, so it lives on a `mgmt_only`
                          interface and the device's primary_ip4 points at it
    peers                 the interface's own `cable_peer`, rather than the cable's terminations

Normalising here is what makes "the two profiles agree" a meaningful statement rather than a
comparison of two different shapes.

Runs inside the Nautobot container, where the API is reachable. Refuses rather than guessing, for the
same reason as its NetBox twin: an inventory built from a database with a missing field is one that
renders and then configures a device wrongly.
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


def token():
    if os.environ.get("TOKEN"):
        return os.environ["TOKEN"].strip()
    with open("/tmp/token.txt") as fh:
        return fh.read().strip()


def get(path, tok):
    req = urllib.request.Request(BASE + path, headers={"Authorization": "Token " + tok})
    with urllib.request.urlopen(req, timeout=30) as resp:
        return json.load(resp)


def nested(obj):
    """Nautobot serialises relations as {"id", "object_type", "url"}: the id is what is useful here."""
    return (obj or {}).get("id")


def main():
    tok = token()
    problems = []

    devices = get("/api/dcim/devices/?limit=0", tok)["results"]
    if not devices:
        print("nautobot holds no devices; seed it first (bin/deploy-nautobot.sh --seed)", file=sys.stderr)
        return 1

    # Fabric-wide facts: the JSON custom field on the location these devices belong to.
    fabric_facts = None
    locations = {}
    for dev in devices:
        loc_id = nested(dev.get("location"))
        if loc_id is None:
            problems.append(f"{dev['name']} has no location, so the fabric-wide facts cannot be found")
            continue
        if loc_id not in locations:
            locations[loc_id] = get(f"/api/dcim/locations/{loc_id}/", tok)
        facts = (locations[loc_id].get("custom_fields") or {}).get("fabric_facts") or {}
        wanted = {k: facts.get(k) for k in REQUIRED_FABRIC_KEYS}
        if not all(wanted.values()):
            problems.append(f"location {locations[loc_id]['name']!r} has no complete fabric_facts "
                            f"custom field (missing "
                            f"{[k for k in REQUIRED_FABRIC_KEYS if not wanted.get(k)]})")
            continue
        if fabric_facts is None:
            fabric_facts = wanted
        elif wanted != fabric_facts:
            problems.append(f"{dev['name']}'s location disagrees with another about the fabric facts")
    if fabric_facts is None:
        print("no location carries the fabric-wide facts; expected a JSON custom field named "
              "fabric_facts", file=sys.stderr)
        for problem in problems:
            print(f"  - {problem}", file=sys.stderr)
        return 1

    # Pools, named by their prefix description, the same convention as the fixture.
    pools = {}
    for prefix in get("/api/ipam/prefixes/?limit=0", tok)["results"]:
        words = (prefix.get("description") or "").split()
        if len(words) >= 2 and words[-1] == "pool":
            pools[words[-2]] = prefix["prefix"]
    for key in ("management", "underlay", "loopback"):
        if key not in pools:
            problems.append(f"no prefix described as '{fabric_facts['fabric']} {key} pool'")

    def addresses_of(iface_id):
        found = get(f"/api/ipam/ip-addresses/?interfaces={iface_id}&limit=0", tok)["results"]
        if len(found) > 1:
            problems.append(f"interface {iface_id} has {len(found)} addresses; the inventory models one")
        return found[0]["address"] if found else None

    def device_of(iface_id):
        """The interface's device, by name."""
        detail = get(f"/api/dcim/interfaces/{iface_id}/", tok)
        dev_id = nested(detail.get("device"))
        for candidate in devices:
            if candidate["id"] == dev_id:
                return candidate
        problems.append(f"interface {iface_id} belongs to a device outside the fabric")
        return None

    nodes = []
    for dev in sorted(devices, key=lambda d: d["name"]):
        facts = (dev.get("local_config_context_data") or {}).get("fabric_facts") or {}
        for key in REQUIRED_DEVICE_KEYS:
            if facts.get(key) in (None, ""):
                problems.append(f"{dev['name']} has no '{key}' in its local config context data")

        # The management address: primary_ip4, resolved to an address.
        primary_id = nested(dev.get("primary_ip4"))
        if primary_id is None:
            problems.append(f"{dev['name']} has no primary_ip4 (the management address)")
            management = None
        else:
            management = get(f"/api/ipam/ip-addresses/{primary_id}/", tok)["address"]

        ports = []
        loop_iface = None
        for iface in get(f"/api/dcim/interfaces/?device_id={dev['id']}&limit=0", tok)["results"]:
            if iface.get("mgmt_only"):
                continue                     # a management port is not a fabric port
            kind = (iface.get("type") or {}).get("value")
            if kind == "virtual":
                if loop_iface is not None:
                    problems.append(f"{dev['name']} has more than one virtual interface")
                loop_iface = iface
                continue
            ports.append(iface)

        if loop_iface is None:
            problems.append(f"{dev['name']} has no virtual interface to serve as its loopback")
            continue
        loop_addr = addresses_of(loop_iface["id"])
        if loop_addr is None:
            problems.append(f"{dev['name']} loopback has no address")

        node_interfaces = []
        node_peers = []
        for port in sorted(ports, key=lambda i: i["name"]):
            addr = addresses_of(port["id"])
            if addr is None:
                problems.append(f"{dev['name']}:{port['name']} has no address")
                continue
            entry = {"name": port["name"], "ipv4": addr, "description": port.get("description", "")}
            peer_id = nested(port.get("cable_peer"))
            if peer_id is None:
                problems.append(f"{dev['name']}:{port['name']} is not cabled to anything")
            else:
                peer_device = device_of(peer_id)
                peer_addr = addresses_of(peer_id)
                if peer_device is None or peer_addr is None:
                    problems.append(f"{dev['name']}:{port['name']} is cabled to something unusable")
                else:
                    peer_facts = (peer_device.get("local_config_context_data") or {}).get("fabric_facts") or {}
                    entry["peer"] = peer_device["name"]
                    node_peers.append({"address": peer_addr.split("/")[0],
                                       "asn": peer_facts.get("asn"),
                                       "description": peer_device["name"]})
            node_interfaces.append(entry)

        nodes.append({
            "name": dev["name"],
            "container": facts.get("container"),
            "role": facts.get("role"),
            "asn": facts.get("asn"),
            "router_id": facts.get("router_id"),
            "management_ipv4": management,
            "loopback": {"interface": loop_iface["name"], "ipv4": loop_addr},
            "interfaces": node_interfaces,
            # Authored, like its NetBox twin; the loopback is only the fallback.
            "advertise": facts.get("advertise") or [loop_addr],
            "peers": node_peers,
        })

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
    stamps = [d["last_updated"] for d in devices]
    snapshot = {
        "source": "nautobot",
        "api": BASE,
        # Committed, so no fetch timestamp: a clock in here makes every re-read a diff.
        "counts": {
            "devices": len(devices),
            "interfaces": sum(len(get(f"/api/dcim/interfaces/?device_id={d['id']}&limit=0", tok)["results"])
                              for d in devices),
            "pools": len(pools),
        },
        "newest_object_change": max(stamps),
        "inventory_sha256": hashlib.sha256(text.encode()).hexdigest(),
        "revision": f"nautobot/{max(stamps).replace(':', '').replace('-', '')[:15]}+"
                    f"{hashlib.sha256(text.encode()).hexdigest()[:12]}",
    }

    print(json.dumps({"inventory_text": text, "sha256": snapshot["inventory_sha256"],
                      "snapshot": snapshot}))
    return 0


if __name__ == "__main__":
    sys.exit(main())
