"""Read the peering back out of Peering Manager's REST API.

The twin of the NetBox and Nautobot checks: the rows existing in the database is one thing, the API
answering them is the thing a consumer uses.

Token: /tmp/token.txt inside the container, written by bin/deploy-peering-manager.sh from the secret.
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
        "/api/peering/autonomous-systems/": 2,          # 65001, 65002
        "/api/peering/direct-peering-sessions/": 2,     # one per direction
        "/api/devices/routers/": 2,                     # s1, s2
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
        for system in get("/api/peering/autonomous-systems/", tok)["results"]:
            print(f"  AS{system['asn']}: {system.get('name')}")
        for session in get("/api/peering/direct-peering-sessions/", tok)["results"]:
            router = session.get("router") or {}
            remote = session.get("autonomous_system") or {}
            print(f"  session via {router.get('display') or router.get('name') or router.get('id')}: "
                  f"{session.get('local_ip_address')} -> {session.get('ip_address')} "
                  f"remote_as={remote.get('asn')} status={session.get('status')}")
    except urllib.error.HTTPError as exc:
        print(f"  FAIL  listing objects: HTTP {exc.code}")
        fail = 1

    return 1 if fail else 0


if __name__ == "__main__":
    sys.exit(main())