"""Set one direct peering session's status, for a drill's positive control.

Runs inside the Peering Manager container like the reader does, and writes over the same API the
reader reads, so a drill proves the whole path (API -> normalised sessions -> comparison) and not a
private shortcut.

    drill-set-status.py <session_id> enabled|disabled

Prints what it changed so a drill log shows the move rather than implying it.
"""

import json
import sys

sys.path.insert(0, "/tmp")
from importlib import util
spec = util.spec_from_file_location("reader", "/tmp/to_sessions.py")
reader = util.module_from_spec(spec)
spec.loader.exec_module(reader)


def main():
    if len(sys.argv) != 3:
        print("usage: drill-set-status.py <session_id> enabled|disabled", file=sys.stderr)
        return 2
    session_id, status = sys.argv[1], sys.argv[2]
    if status not in ("enabled", "disabled"):
        print(f"refusing: {status!r} is not a session status", file=sys.stderr)
        return 2
    before = reader.api(f"/api/peering/direct-peering-sessions/{session_id}/")
    after = reader.api(f"/api/peering/direct-peering-sessions/{session_id}/",
                       payload={"status": status}, method="PATCH")
    print(json.dumps({
        "session_id": int(session_id),
        "was": reader.value_of(before.get("status")),
        "now": reader.value_of(after.get("status")),
        "peer": after.get("ip_address"),
        "device": (after.get("router") or {}).get("name"),
    }))
    return 0


if __name__ == "__main__":
    sys.exit(main())