"""Read the fixture back through NetBox's REST API.

The database is where the rows are; the API is what a later phase (or a reviewer) actually consumes,
so this is the check that matters. It runs inside the NetBox container against its own API.

Token: read from /tmp/token.txt (written by the seed) or the TOKEN environment variable.

Exits non-zero unless the objects the fabric fixture promises are all readable, so it can be used the
same way as the other verify-* scripts.
"""

import json
import os
import sys
import urllib.error
import urllib.request

BASE = "http://127.0.0.1:8080"


def token():
    if os.environ.get("TOKEN"):
        return os.environ["TOKEN"].strip()
    with open("/tmp/token.txt") as fh:
        return fh.read().strip()


def get(path, tok, scheme="Bearer"):
    # NetBox 4.5+ v2 tokens are presented with the Bearer scheme; the legacy `Token` scheme is still
    # accepted for v1 tokens. Which one works is a property of how the token was created, so the check
    # discovers it instead of assuming.
    req = urllib.request.Request(BASE + path, headers={"Authorization": f"{scheme} {tok}"})
    with urllib.request.urlopen(req, timeout=20) as resp:
        return json.load(resp)


def scheme_that_works(tok):
    for scheme in ("Bearer", "Token"):
        try:
            get("/api/dcim/devices/", tok, scheme)
            return scheme
        except urllib.error.HTTPError as exc:
            print(f"  note: {scheme} scheme rejected with HTTP {exc.code}")
    return None


def main():
    tok = token()
    fail = 0
    scheme = scheme_that_works(tok)
    if not scheme:
        print("  FAIL  the API rejected the token under both the Bearer and Token schemes")
        return 1
    print(f"  PASS  authenticated to the API with the {scheme} scheme")
    expected = {
        "/api/dcim/devices/": 2,        # s1, s2
        "/api/dcim/interfaces/": 4,     # Loopback0 + Ethernet0 per node
        "/api/ipam/ip-addresses/": 6,   # two loopbacks, two link addresses, two management addresses
        "/api/ipam/asns/": 2,           # 65001, 65002
        "/api/dcim/cables/": 1,         # the s1 <-> s2 link
        "/api/ipam/prefixes/": 3,       # management, underlay, loopback pools
    }
    for path, want in expected.items():
        try:
            count = get(path, tok, scheme)["count"]
        except urllib.error.HTTPError as exc:
            print(f"  FAIL  {path}: HTTP {exc.code}")
            fail = 1
            continue
        if count >= want:
            print(f"  PASS  {path} count={count}")
        else:
            print(f"  FAIL  {path} count={count}, expected at least {want}")
            fail = 1

    try:
        for dev in get("/api/dcim/devices/", tok, scheme)["results"]:
            print(f"  device {dev['name']}: role={dev['role']['name']} site={dev['site']['name']} "
                  f"oob={dev.get('oob_ip')} desc={dev.get('description')}")
        for asn in get("/api/ipam/asns/", tok, scheme)["results"]:
            print(f"  asn {asn['asn']}: {asn.get('description')}")
        for cable in get("/api/dcim/cables/", tok, scheme)["results"]:
            ends = []
            for term in cable.get("a_terminations", []) + cable.get("b_terminations", []):
                obj = term.get("object") or {}
                ends.append(obj.get("display") or obj.get("name") or term.get("display") or "?")
            print(f"  cable {cable['label']}: {ends}")
    except urllib.error.HTTPError as exc:
        print(f"  FAIL  listing objects: HTTP {exc.code}")
        fail = 1

    return 1 if fail else 0


if __name__ == "__main__":
    sys.exit(main())
