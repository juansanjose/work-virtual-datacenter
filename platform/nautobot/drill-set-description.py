"""Change one interface description through the Nautobot API. Drill use only.

The counterpart of platform/netbox/drill-set-description.py, for the agreement drill: to prove that a
comparison between the two profiles can fail, one profile has to be able to disagree with the other.
This makes that change, in Nautobot only.

    drill-set-description.py <device> <interface> <description>

Runs inside the Nautobot container and uses the lab token in /tmp/token.txt.
"""

import json
import sys
import urllib.error
import urllib.request

BASE = "http://127.0.0.1:8080"


def request(method, path, tok, body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method,
                                headers={"Authorization": "Token " + tok,
                                         "Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=30) as resp:
        return json.load(resp)


def main():
    if len(sys.argv) != 4:
        print(__doc__)
        return 2
    device, interface, description = sys.argv[1:4]
    tok = open("/tmp/token.txt").read().strip()

    devices = request("GET", f"/api/dcim/devices/?name={device}", tok)["results"]
    if not devices:
        print(f"no device named {device!r} in Nautobot", file=sys.stderr)
        return 1
    found = request("GET", f"/api/dcim/interfaces/?device_id={devices[0]['id']}&name={interface}", tok)["results"]
    if not found:
        print(f"no interface {interface!r} on {device!r} in Nautobot", file=sys.stderr)
        return 1

    updated = request("PATCH", f"/api/dcim/interfaces/{found[0]['id']}/", tok,
                      {"description": description})
    print(f"  {device}:{interface} description is now {updated['description']!r}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
