"""Read this fabric's BGP sessions out of Peering Manager and normalise them.

Runs inside the Peering Manager container (its API is only reachable there) and prints one JSON
document: the normalised sessions, and a snapshot describing what was read.

Why sessions, and not prefixes. A device inventory answers "what is this box, what addresses does it
have, what does it advertise" -- NetBox owns that, and `advertise` is authored there. Peering Manager
answers a different question: which autonomous systems this fabric peers with, over which local and
remote addresses, and whether that session is meant to be up. A working neighbour needs both halves,
so each is read from the source that models it and the engine refuses when they disagree. Copying the
prefixes into a third place would just create a second thing to keep in step.

The API shape was read out of the running pinned image, not assumed:

  - auth is `Token <key>` (this image's DRF layer), not `Bearer`
  - a session carries BOTH sides: `local_autonomous_system`/`local_ip_address` and
    `autonomous_system`/`ip_address`, so one row describes a whole session
  - `router.name` is the device name this fabric uses (`s1`, `s2`), and `router.hostname` is where it
    is reachable
  - `status` is a choice serialised as {"value","label"}, so it is read as a mapping with a bare
    string tolerated
  - `ip_address` arrives with a /32 (a host route) and is normalised to the bare address, because
    that is what `show bgp summary` reports and what the inventory records

Not importable on the host, and it imports nothing from Peering Manager's Django apps on purpose: it
reads over HTTP so that what it sees is what the API serves, which is also what a Nautobot, a script
or a person would see.
"""

import json
import hashlib
import sys
import urllib.request

BASE = "http://127.0.0.1:8080"
TOKEN_FILE = "/tmp/pm-token"
PAGE = 200


def api(path, payload=None, method=None):
    token = open(TOKEN_FILE).read().strip()
    data = json.dumps(payload).encode() if payload is not None else None
    req = urllib.request.Request(
        BASE + path,
        data=data,
        method=method or ("PATCH" if data else "GET"),
        headers={"Authorization": f"Token {token}", "Accept": "application/json",
                 "Content-Type": "application/json"},
    )
    return json.loads(urllib.request.urlopen(req, timeout=30).read())


def all_pages(path):
    out, url = [], path
    while url:
        page = api(url)
        out.extend(page.get("results", []))
        url = page.get("next") or None
        if url:
            url = url.replace(BASE, "")
    return out


def value_of(field):
    """Choice fields are {"value","label"} over the API and plain strings in the models."""
    if isinstance(field, dict):
        return field.get("value")
    return field


def bare(address):
    """10.1.0.2/32 -> 10.1.0.2, because that is the form a device reports a peer in."""
    return (address or "").split("/")[0]


def main():
    sessions = []
    for s in all_pages(f"/api/peering/direct-peering-sessions/?limit={PAGE}"):
        router = s.get("router") or {}
        sessions.append({
            "session_id": s.get("id"),
            "device": router.get("name"),
            "hostname": router.get("hostname"),
            "local_asn": (s.get("local_autonomous_system") or {}).get("asn"),
            "local_address": s.get("local_ip_address"),
            "peer_address": bare(s.get("ip_address")),
            "peer_asn": (s.get("autonomous_system") or {}).get("asn"),
            "status": value_of(s.get("status")),
            "passive": bool(s.get("passive")),
            "multihop_ttl": s.get("multihop_ttl"),
            "relationship": value_of(s.get("relationship")),
            "description": s.get("description") or "",
        })
    sessions.sort(key=lambda x: (x["device"] or "", x["peer_address"] or ""))

    text = json.dumps(sessions, indent=2, sort_keys=True) + "\n"
    digest = hashlib.sha256(text.encode()).hexdigest()
    routers = all_pages(f"/api/devices/routers/?limit={PAGE}")

    snapshot = {
        "source": "peering-manager",
        "api": BASE,
        "counts": {
            "routers": len(routers),
            "sessions": len(sessions),
            "enabled": sum(1 for s in sessions if s["status"] == "enabled"),
            "devices": len({s["device"] for s in sessions}),
            "peer_asns": len({s["peer_asn"] for s in sessions}),
        },
        "sessions_sha256": digest,
        # Content-addressed for the same reason the inventory snapshots are: this file is committed, and
        # a clock in it would turn every re-read into a diff, and a write-and-revert drill into a dirty tree.
        "revision": f"peering-manager/{digest[:12]}",
    }

    print(json.dumps({"sessions_text": text, "sha256": digest, "snapshot": snapshot}))
    return 0


if __name__ == "__main__":
    sys.exit(main())