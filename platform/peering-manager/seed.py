"""Seed Peering Manager with this fabric's peering: two autonomous systems, two routers, two sessions.

Runs inside the Peering Manager container through
`manage.py shell -c "exec(open('/tmp/seed.py').read())"`, after bin/deploy-peering-manager.sh has
converted inventory/fabric-a.yaml to JSON on the host.

Why this profile exists at all: a device inventory (NetBox, Nautobot) answers "what is this box and
what addresses does it have". Peering is a different question -- which autonomous systems are we
peering with, over which addresses, with which relationship -- so it gets its own model space rather
than more custom fields on a device.

Every model and field used here was read out of the pinned image (`peering.AutonomousSystem`,
`peering.DirectPeeringSession`, `devices.Router`), not assumed from another project's shape:

  - a session carries BOTH sides: `local_autonomous_system`/`local_ip_address` and
    `autonomous_system`/`ip_address`, so one row describes a whole session
  - `status` on a session is a choice field whose values include `enabled`
  - a `Router` needs name, hostname and status, and is what ties a local AS to a device
  - a `Platform` is optional but is where a NAPALM driver belongs, and SONiC has one

Idempotent on natural keys, and it reports per-section problems instead of aborting: a seed that can
only pass or die hides which half of the data landed.

Not importable on the host: it imports Peering Manager's own Django apps, so a language server outside
the container flags every import below. It only ever runs inside the container.
"""

import json

from bgp.models import Relationship
from devices.models import Platform, Router
from peering.models import AutonomousSystem, DirectPeeringSession

INV = "/tmp/fabric-a.json"
inv = json.load(open(INV))
fabric = inv["fabric"]
problems = []


def make(cls, **kwargs):
    try:
        return cls.objects.get_or_create(**kwargs)[0], None
    except Exception as exc:  # noqa: BLE001
        problems.append(f"{cls.__name__}: {type(exc).__name__}: {exc}")
        return None, exc


# --- autonomous systems ---------------------------------------------------------------------------
systems = {}
for node in inv["nodes"]:
    asn, _ = make(AutonomousSystem, asn=node["asn"],
                  defaults={"name": f"{node['name']} ({node['role']}, {fabric})",
                            # No PeeringDB access from this lab, so nothing is synced from it.
                            "affiliated": False})
    systems[node["name"]] = asn

# --- routers --------------------------------------------------------------------------------------
# The management address is the router's hostname: it is how this fabric is reached (docker exec in the
# lab, but the address is what identifies the box).
platform, _ = make(Platform, name="SONiC", slug="sonic",
                   defaults={"napalm_driver": "sonic", "description": "SONiC virtual switch"})
routers = {}
for node in inv["nodes"]:
    router, _ = make(Router, name=node["name"],
                     defaults={"hostname": node["management_ipv4"].split("/")[0],
                               "status": "enabled",
                               "platform": platform,
                               "local_autonomous_system": systems[node["name"]],
                               "description": f"{node['container']}, {fabric}"})
    routers[node["name"]] = router

# --- sessions -------------------------------------------------------------------------------------
# One row per direction, because a session is modelled from a router outward: s1's row describes what
# s1 does with s2, and s2's row is its own record of the same wire.
#
# `relationship` is a ForeignKey into `bgp.Relationship` (name, slug, color), not a string -- assigning
# "private" raises `ValueError: ... must be a "Relationship" instance`. The model lives in the `bgp`
# app, not `peering`, which is the kind of thing worth reading rather than guessing.
relationship, _ = make(Relationship, slug="private-peering",
                       defaults={"name": "Private Peering", "color": "3f51b5",
                                 "description": "A private interconnection between two autonomous systems"})
session_note = "created"
for node in inv["nodes"]:
    for peer in node["peers"]:
        local_ip = next(i["ipv4"] for i in node["interfaces"] if i.get("peer") == peer["description"])
        # Peering Manager validates that both ends of a session sit in the same subnet, so the peer is
        # stored with the LINK's prefix and not as a /32. Storing the bare address (which becomes
        # 10.1.0.2/32) makes the row unmodifiable through the API afterwards -- a PATCH is refused with
        # "10.1.0.1/30 and 10.1.0.2/32 don't belong to the same subnet" -- which is how this was found,
        # by a drill trying to disable the session. The reader strips the prefix back to the bare
        # address, because that is the form a device reports a peer in.
        prefix_len = local_ip.split("/")[1]
        peer_ip = f"{peer['address']}/{prefix_len}"
        try:
            existing = None
            for candidate in DirectPeeringSession.objects.filter(router=routers[node["name"]]):
                if str(candidate.ip_address).split("/")[0] == peer["address"]:
                    existing = candidate
                    break
            if existing:
                if str(existing.ip_address) != peer_ip:
                    # A queryset update rather than save(): the intent is to correct data the model
                    # would never have accepted through a form, and there is nothing else to touch.
                    DirectPeeringSession.objects.filter(pk=existing.pk).update(ip_address=peer_ip)
                    session_note = f"corrected session {existing.pk}: {existing.ip_address} -> {peer_ip}"
                else:
                    session_note = "already present"
                continue
            DirectPeeringSession.objects.create(
                router=routers[node["name"]],
                local_autonomous_system=systems[node["name"]],
                autonomous_system=systems[peer["description"]],
                local_ip_address=local_ip,
                ip_address=peer_ip,
                relationship=relationship,
                status="enabled",
                description=f"{node['name']} -> {peer['description']} over {inv['pools']['underlay']}",
            )
        except Exception as exc:  # noqa: BLE001
            session_note = f"FAILED: {type(exc).__name__}: {exc}"
            problems.append(f"session {node['name']}->{peer['description']}: {session_note}")

# --- what was made --------------------------------------------------------------------------------
print(f"SEED fabric={fabric} autonomous_systems={AutonomousSystem.objects.count()} "
      f"routers={Router.objects.count()} sessions={DirectPeeringSession.objects.count()} "
      f"session_note={session_note}")
for system in AutonomousSystem.objects.order_by("asn"):
    print(f"SEED as {system.asn} {system.name}")
for router in Router.objects.order_by("name"):
    print(f"SEED router {router.name} hostname={router.hostname} local_as={router.local_autonomous_system} "
          f"status={router.status}")
for session in DirectPeeringSession.objects.order_by("router__name"):
    print(f"SEED session {session.router.name}: {session.local_ip_address} -> {session.ip_address} "
          f"AS{session.autonomous_system.asn} {session.relationship} {session.status}")
print(f"SEED problems={problems if problems else 'none'}")