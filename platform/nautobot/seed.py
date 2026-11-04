"""Seed Nautobot from the same fabric fixture NetBox is seeded from.

Runs inside the Nautobot container through `nautobot-server shell -c "exec(open('/tmp/seed.py').read())"`,
after bin/deploy-nautobot.sh converts inventory/fabric-a.yaml to JSON on the host.

Every model, field and choice used below was read out of the pinned image rather than assumed, because
Nautobot 3.x differs from NetBox in ways that matter:

  - `Role` lives in `extras`, not `dcim`, and needs its content types
  - `Location`/`LocationType` replace the old `Site`
  - most objects require a `Status`, which itself carries content types
  - an `IPAddress` does not attach to an interface directly; the link is `IPAddressToInterface`
  - there is no ASN model, so each node's ASN is recorded on its location's `asn`... which is the
    site's ASN, so it goes in the device's description instead, and this script says so rather than
    inventing a field
  - a cable's ends are rows in `CableToCableTermination` with a `cable_end` of A or B

Idempotent on natural keys. Failures are reported per section instead of aborting the run, so one
unsupported object does not hide the rest.

Not importable on the host: it imports Nautobot's own Django apps, so a language server outside the
container will flag every import below. That is expected -- it only ever runs inside the container.
"""

import json
import os

from django.contrib.contenttypes.models import ContentType
from nautobot.dcim.models import (
    Cable,
    CableToCableTermination,
    Device,
    DeviceType,
    Interface,
    Location,
    LocationType,
    Manufacturer,
)
from nautobot.extras.models import CustomField, Role, Status
from nautobot.ipam.models import IPAddress, IPAddressToInterface, Prefix, RIR
from nautobot.users.models import Token

INV = "/tmp/fabric-a.json"
inv = json.load(open(INV))
fabric = inv["fabric"]
problems = []

# House-keeping before seeding: an earlier run of this script created interfaces while the device
# rows could not be created (Nautobot's Device has no `description` field), leaving components with no
# device. They are dangling rows, so they go before anything is counted.
#
# They cannot be removed through the ORM: Nautobot's Interface.delete() dereferences `self.device` and
# dies on None. So the through rows go first (Django cascades in Python, not in the schema), then the
# orphaned components themselves.
from django.db import connection  # noqa: E402

with connection.cursor() as cur:
    cur.execute("SELECT id FROM dcim_interface WHERE device_id IS NULL")
    orphans = [row[0] for row in cur.fetchall()]
if orphans:
    print(f"SEED cleanup: removing {len(orphans)} interface(s) left without a device")
    with connection.cursor() as cur:
        cur.execute("DELETE FROM ipam_ipaddresstointerface WHERE interface_id = ANY(%s)", [orphans])
        cur.execute("DELETE FROM dcim_interface WHERE id = ANY(%s)", [orphans])


def status_for(model, name="Active", color="4caf50"):
    """Nautobot attaches a Status to most objects, and a Status only applies to content types it is
    associated with -- so each new status has to be wired to the models that will use it."""
    ct = ContentType.objects.get_for_model(model)
    st, _ = Status.objects.get_or_create(name=name, defaults={"color": color})
    st.content_types.add(ct)
    return st


def make(cls, **kwargs):
    """get_or_create on the fields given, tolerating a row that already exists.

    The first parameter is `cls`, not `model`: `DeviceType` takes a `model=` argument of its own
    (`model="VS"`), which would collide with a parameter named `model`.
    """
    try:
        return cls.objects.get_or_create(**kwargs)[0], None
    except Exception as exc:  # noqa: BLE001
        problems.append(f"{cls.__name__}: {type(exc).__name__}: {exc}")
        return None, exc


# --- location -------------------------------------------------------------------------------------
site_ct = ContentType.objects.get_for_model(Location)
lt, _ = LocationType.objects.get_or_create(name="Site", defaults={"nestable": False})
lt.content_types.add(site_ct)
site, _ = make(Location, name=f"lab {fabric}", location_type=lt, status=status_for(Location))

# The fabric-wide facts need a home in Nautobot too. Nautobot's ConfigContext would be the natural
# one, but it requires a non-null generic `owner` (a GitRepository or similar), and inventing an owner
# record to hold four key/value pairs is worse than using a JSON custom field on the location that
# *is* the fabric. Both profiles therefore carry site-level JSON; the mechanisms differ and the reader
# must not assume one.
loc_ct = ContentType.objects.get_for_model(Location)
facts_field, _ = make(CustomField, key="fabric_facts", label="Fabric facts",
                      defaults={"type": "json",
                                "description": "Fabric-wide facts and the metadata naming the fabric",
                                "weight": 100, "required": False})
if facts_field:
    facts_field.content_types.add(loc_ct)
if site is not None:
    try:
        site._custom_field_data["fabric_facts"] = {
            "fabric": fabric,
            "provider": inv.get("provider"),
            "management": inv.get("management"),
            "options": inv["options"],
        }
        site.save()
    except Exception as exc:  # noqa: BLE001
        problems.append(f"location custom fields: {type(exc).__name__}: {exc}")

# --- device identity ------------------------------------------------------------------------------
mfr, _ = make(Manufacturer, name="SONiC")
dtype, _ = make(DeviceType, manufacturer=mfr, model="VS", defaults={"u_height": 1, "is_full_depth": False})
device_ct = ContentType.objects.get_for_model(Device)
role, _ = Role.objects.get_or_create(name="spine", defaults={"color": "2196f3"})
role.content_types.add(device_ct)

prefix_role = None
for key, pool in inv["pools"].items():
    net, _, length = pool.partition("/")
    p, _ = make(Prefix, network=net, prefix_length=int(length),
                defaults={"status": status_for(Prefix), "description": f"{fabric} {key} pool"})

rir, _ = make(RIR, name="Private", defaults={"is_private": True})


def ip(address, iface=None, description=""):
    """An address, and -- when it belongs to an interface -- the row that attaches it there."""
    host, _, length = address.partition("/")
    obj, _ = make(IPAddress, host=host, mask_length=int(length),
                  defaults={"status": status_for(IPAddress), "description": description})
    if obj and iface and not IPAddressToInterface.objects.filter(ip_address=obj, interface=iface).exists():
        IPAddressToInterface.objects.create(ip_address=obj, interface=iface)
    return obj


devices = {}
for node in inv["nodes"]:
    dev, _ = make(Device, name=node["name"],
              defaults={"device_type": dtype, "role": role, "location": site,
                        "status": status_for(Device),
                        # Nautobot's Device has no `description` field (it has `comments`), and
                        # Nautobot 3.2 has no ASN model either: the ASN is stated where a reader
                        # looks rather than stored in a field that does not exist.
                        "comments": f"{node['role']}, AS{node['asn']}, {node['container']}"})
    devices[node["name"]] = dev

    # Per-device facts. Nautobot *does* have local config context data as a concrete JSON field on the
    # device (NetBox 4.7 does not), so this is the same information as the NetBox profile keeps in a
    # custom field, in the mechanism Nautobot actually provides. Nested under one key so the reader
    # knows which data is the fabric's bookkeeping and which is a device's own context.
    if dev is not None:
        dev.local_config_context_data = {"fabric_facts": {
            "asn": node["asn"],
            "role": node["role"],
            "container": node["container"],
            "router_id": node["router_id"],
            # Advertised prefixes are a routing-policy decision, stored rather than inferred, so a
            # change to them can be authored here and reach the fabric through the renderer.
            "advertise": node["advertise"],
        }}
        dev.save()

    lo = node["loopback"]
    lo_if, _ = make(Interface, device=dev, name=lo["interface"],
                    defaults={"type": "virtual", "status": status_for(Interface, color="2196f3"),
                              "enabled": True, "mgmt_only": False, "description": "router id"})
    ip(lo["ipv4"], lo_if, "loopback")

    for iface in node["interfaces"]:
        port, _ = make(Interface, device=dev, name=iface["name"],
                       defaults={"type": "1000base-t", "status": status_for(Interface),
                                 "enabled": True, "mgmt_only": False,
                                 "description": iface["description"]})
        ip(iface["ipv4"], port, iface["description"])

    # The management address needs an interface to live on. Nautobot has no out-of-band address field
    # (NetBox has oob_ip) and its primary_ip4 must belong to one of the device's own interfaces, so each
    # device gets a management-only port carrying that address. `mgmt_only` is what marks it as not a
    # fabric port, which is how the reader knows to exclude it from the interfaces the fabric uses --
    # and why the two profiles can still produce the same inventory from different models.
    mgmt_port, _ = make(Interface, device=dev, name="mgmt0",
                        defaults={"type": "1000base-t", "status": status_for(Interface),
                                  "enabled": True, "mgmt_only": True, "description": "management"})
    mgmt_ip = ip(node["management_ipv4"], mgmt_port, "management")
    if dev is not None and mgmt_ip is not None:
        dev.primary_ip4 = mgmt_ip
        dev.save()

# --- the link -------------------------------------------------------------------------------------
# Cable ends are rows in the join table (CableToCableTermination), one with cable_end A and one B.
cable_note = "created"
for node in inv["nodes"]:
    for iface in node["interfaces"]:
        peer = iface.get("peer")
        if not peer or node["name"] > peer:
            continue
        a = Interface.objects.filter(device__name=node["name"], name=iface["name"]).first()
        peer_iface = next(i["name"] for n in inv["nodes"] if n["name"] == peer for i in n["interfaces"])
        b = Interface.objects.filter(device__name=peer, name=peer_iface).first()
        if not a or not b:
            cable_note = "skipped: an end was not found"
            continue
        # Already wired? The join table is the record of that, not a field on the interface.
        if CableToCableTermination.objects.filter(interface__in=[a, b]).exists():
            cable_note = "already present"
            continue
        try:
            cable = Cable.objects.create(label=f"{a.device.name}:{a.name} <-> {b.device.name}:{b.name}",
                                        status=status_for(Cable))
            CableToCableTermination.objects.create(cable=cable, cable_end="A", interface=a)
            CableToCableTermination.objects.create(cable=cable, cable_end="B", interface=b)
        except Exception as exc:  # noqa: BLE001
            cable_note = f"FAILED: {type(exc).__name__}: {exc}"
            problems.append(f"cable: {cable_note}")

# --- API token ------------------------------------------------------------------------------------
# Nautobot's token is a plain 40-character key, stored as-is, presented as `Authorization: Token <key>`.
from django.contrib.auth import get_user_model  # noqa: E402

user = get_user_model().objects.get(username="admin")
# The entrypoint re-keys the admin's *first* token row back to NAUTOBOT_SUPERUSER_API_TOKEN on every
# start. Two token rows for one user is therefore a landmine: if the row it picks does not hold that
# key while another row does, the container dies on
# `duplicate key value violates unique constraint "users_token_key_key"` and crash-loops -- which is
# exactly what happened here. So the seed keeps exactly the entrypoint's token and removes any other,
# rather than minting its own. Nautobot stores token keys in the clear, so it reads back, not guesses.
wanted = os.environ.get("NAUTOBOT_SUPERUSER_API_TOKEN")
if wanted:
    removed = Token.objects.filter(user=user).exclude(key=wanted).delete()[0]
    if removed:
        print(f"SEED cleanup: removed {removed} extra token row(s); the entrypoint re-keys one row only")
tok = Token.objects.filter(user=user).order_by("created").first()
if tok is None:
    import secrets  # noqa: E402

    tok = Token.objects.create(user=user, key=wanted or secrets.token_hex(20))

# --- what was made --------------------------------------------------------------------------------
print(f"SEED fabric={fabric} location={site.name if site else None} devices={Device.objects.count()} "
      f"interfaces={Interface.objects.count()} ipaddresses={IPAddress.objects.count()} "
      f"prefixes={Prefix.objects.count()} cables={Cable.objects.count()} cable_note={cable_note}")
for dev in Device.objects.order_by("name"):
    addrs = sorted(str(i.ip_address) for i in IPAddressToInterface.objects.filter(interface__device=dev))
    print(f"SEED device {dev.name} status={dev.status} role={dev.role} addresses={addrs}")
for p in Prefix.objects.order_by("network"):
    print(f"SEED prefix {p} {p.description}")
print(f"SEED problems={problems if problems else 'none'}")
print(f"TOKEN={tok.key}")
with open("/tmp/token.txt", "w") as fh:
    fh.write(tok.key)
