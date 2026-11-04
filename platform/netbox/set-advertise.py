"""Set a device's advertised prefixes in NetBox, through the API.

This is the "author the change in the source of truth" step of the routing-policy drill: what a device
advertises is a policy decision, and the point of the exercise is that the decision is made in the
database and reaches the fabric through the renderer, not by editing a device or a file.

    set-advertise.py <device> <prefix> [<prefix> ...]

Reads the device's existing `fabric_facts` custom field, replaces `advertise`, and PATCHes it back, so
the other facts (asn, role, container, router id) survive. Runs inside the NetBox container.
"""

import json
import sys
import urllib.error
import urllib.request

BASE = "http://127.0.0.1:8080"


def request(method, path, tok, body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method,
                                headers={"Authorization": "Bearer " + tok,
                                         "Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=30) as resp:
        return json.load(resp)


def main():
    if len(sys.argv) < 3:
        print(__doc__)
        return 2
    device, prefixes = sys.argv[1], sys.argv[2:]
    tok = open("/tmp/token.txt").read().strip()

    found = request("GET", f"/api/dcim/devices/?name={device}", tok)["results"]
    if not found:
        print(f"no device named {device!r} in NetBox", file=sys.stderr)
        return 1
    dev = found[0]
    custom = dev.get("custom_fields") or {}
    facts = dict(custom.get("fabric_facts") or {})
    if not facts:
        print(f"{device!r} has no fabric_facts custom field to edit", file=sys.stderr)
        return 1

    before = facts.get("advertise")
    facts["advertise"] = prefixes
    updated = request("PATCH", f"/api/dcim/devices/{dev['id']}/", tok,
                      {"custom_fields": {"fabric_facts": facts}})
    after = (updated.get("custom_fields") or {}).get("fabric_facts", {}).get("advertise")
    print(f"  {device}: advertised was {before}, is now {after}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
