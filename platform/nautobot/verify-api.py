"""Read the same fixture back out of Nautobot's REST API.

The Nautobot twin of the NetBox check: the database is where the rows are, the API is what a consumer
uses. Nautobot's token is a plain key presented as `Authorization: Token <key>`.

Token: /tmp/token.txt inside the container (written by the seed) or the TOKEN environment variable.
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


def get(path, tok):
    req = urllib.request.Request(BASE + path, headers={"Authorization": "Token " + tok})
    with urllib.request.urlopen(req, timeout=20) as resp:
        return json.load(resp)


def main():
    tok = token()
    fail = 0
    expected = {
        "/api/dcim/devices/": 2,        # s1, s2
        "/api/dcim/interfaces/": 4,     # Loopback0 + Ethernet0 per node
        "/api/ipam/ip-addresses/": 6,   # two loopbacks, two link addresses, two management addresses
        "/api/ipam/prefixes/": 3,       # management, underlay, loopback pools
        "/api/dcim/locations/": 1,      # lab fabric-a
    }
    for path, want in expected.items():
        try:
            count = get(path, tok)["count"]
        except urllib.error.HTTPError as exc:
            body = exc.read()[:200].decode(errors="replace")
            print(f"  FAIL  {path}: HTTP {exc.code} {body}")
            fail = 1
            continue
        if count >= want:
            print(f"  PASS  {path} count={count}")
        else:
            print(f"  FAIL  {path} count={count}, expected at least {want}")
            fail = 1

    try:
        for dev in get("/api/dcim/devices/", tok)["results"]:
            # Print these raw: Nautobot's serializers return URLs, nested objects or ids depending on
            # the endpoint, and a check has no business pretending to know which.
            print(f"  device {dev['name']}: status={dev.get('status')} role={dev.get('role')} "
                  f"location={dev.get('location')} comments={dev.get('comments')}")
        for cable in get("/api/dcim/cables/", tok)["results"]:
            print(f"  cable {cable.get('label')}")
    except urllib.error.HTTPError as exc:
        print(f"  FAIL  listing objects: HTTP {exc.code}")
        fail = 1

    return 1 if fail else 0


if __name__ == "__main__":
    sys.exit(main())
