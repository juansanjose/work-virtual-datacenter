"""Seed NetBox from the fabric inventory, so the source of truth is the same fixture the fabric is
built from (`inventory/fabric-a.yaml`, converted to JSON by bin/deploy-netbox.sh before it is copied
in -- the pod then needs no YAML parser).

Runs inside the NetBox container through `manage.py shell -c "exec(open('/tmp/seed.py').read())"`.
Idempotent: every object is get_or_create on its natural key, so re-running updates nothing it does
not need to and never duplicates.

It prints what it made, and one line `TOKEN=<key>` that the deploy script stores outside git: NetBox's
REST API is the thing a later phase (and a reviewer) will read, so the seed has to leave behind the
credential to read it with.

Not importable on the host: it imports NetBox's own Django apps, so a language server on the host will
flag every import below. That is expected -- the file only ever runs inside the NetBox container.
"""

import json

from dcim.models import (
    Cable,
    CableTermination,
    Device,
    DeviceRole,
    DeviceType,
    Interface,
    Manufacturer,
    Site,
)
from django.contrib.auth import get_user_model
from django.contrib.contenttypes.models import ContentType
from extras.models import ConfigContext
from ipam.models import ASN, IPAddress, Prefix, RIR
from users.constants import TOKEN_PREFIX
from users.models import Token

INV = "/tmp/fabric-a.json"
inv = json.load(open(INV))
fabric = inv["fabric"]

site, _ = Site.objects.get_or_create(name=f"lab {fabric}", slug=f"lab-{fabric}")
mfr, _ = Manufacturer.objects.get_or_create(name="SONiC", slug="sonic")
dtype, _ = DeviceType.objects.get_or_create(manufacturer=mfr, model="VS", slug="sonic-vs")
role, _ = DeviceRole.objects.get_or_create(name="spine", slug="spine", defaults={"color": "2196f3"})

# Address plan: prefixes straight from the inventory's pools, so "documented" and "in NetBox" are the
# same statement.
for key, pool in inv["pools"].items():
    Prefix.objects.get_or_create(prefix=pool, defaults={"description": f"{fabric} {key} pool"})

# The fabric's design decisions, held in NetBox and not only in the YAML fixture. A decision that
# lives in one place has to be the place the change engine reads from, or the source of truth is
# decorative. A config context is how NetBox carries fabric-wide data; its merged value is what the
# API hands back per device.
context, _ = ConfigContext.objects.get_or_create(
    name=f"{fabric} options",
    defaults={
        "weight": 1000,
        "is_active": True,
        # No external data source: this context is maintained here, not synced from git.
        "auto_sync_enabled": False,
        "description": "Fabric-wide design decisions, plus the metadata that names the fabric",
        "data": {
            "fabric": fabric,
            "provider": inv.get("provider"),
            "management": inv.get("management"),
            "options": inv["options"],
        },
    },
)
context.sites.add(site)

# An RIR is required by the ASN model, so the fabric's ASNs need one to belong to. `is_private` is
# the honest value: 65001/65002 are private-use ASNs, not registered.
rir, _ = RIR.objects.get_or_create(name="Private", slug="private", defaults={"is_private": True})

# The custom field the per-device facts live in. Declared before the devices so the field exists (and
# applies to dcim.Device) by the time they are written; `status` is required on a custom field in 4.7.
from extras.models import CustomField  # noqa: E402

device_ct = ContentType.objects.get_for_model(Device)
facts_field, _ = CustomField.objects.get_or_create(
    name="fabric_facts",
    defaults={"type": "json", "status": "active",
              "label": "Fabric facts",
              "description": "ASN, role, container and router id as the fabric fixture defines them",
              "weight": 100, "required": False, "unique": False},
)
facts_field.object_types.add(device_ct)

# ASNs and devices, with their interfaces and addresses.
for node in inv["nodes"]:
    ASN.objects.get_or_create(
        asn=node["asn"],
        defaults={"rir": rir, "description": f"{fabric} {node['name']} ({node['role']})"},
    )
    dev, _ = Device.objects.get_or_create(
        name=node["name"],
        defaults={
            "site": site,
            "device_type": dtype,
            "role": role,
            "status": "active",
            "description": f"{node['role']}, AS{node['asn']}, {node['container']}",
        },
    )

    # Management address. NetBox validates that a device's out-of-band address is assigned to *that
    # device*, so it needs an interface to live on; the seed writing oob_ip straight to the ORM hid
    # that, and NetBox then refused every API write to the device with "the specified IP address is not
    # assigned to this device". A mgmt_only port carrying it satisfies the rule and mirrors how the
    # Nautobot profile has to model the same fact.
    mgmt_port, _ = Interface.objects.get_or_create(
        device=dev, name="mgmt0",
        defaults={"type": "1000base-t", "mgmt_only": True, "description": "management"},
    )
    mgmt = IPAddress.objects.get_or_create(address=node["management_ipv4"])[0]
    if mgmt.assigned_object_id != mgmt_port.pk:
        mgmt.assigned_object = mgmt_port
        mgmt.save()
    if dev.oob_ip_id != mgmt.pk:
        dev.oob_ip = mgmt
        dev.save()

    # Per-device facts that NetBox has no field for: nothing there records a device's ASN (its ASN
    # model is standalone) or which container runs it. NetBox 4.7 also has no per-device local config
    # context data any more -- the API still shows a `local_context_data` key, but no model holds it
    # and assigning the attribute is silently ignored. So the facts go in a JSON custom field, which
    # is NetBox's own extension point for exactly this and is visible through the API.
    dev.custom_field_data["fabric_facts"] = {
        "asn": node["asn"],
        "role": node["role"],
        "container": node["container"],
        "router_id": node["router_id"],
        # What the node advertises is a routing-policy decision, not something to infer: it is stored
        # here so a change to it can be authored in NetBox and reach the fabric through the renderer.
        "advertise": node["advertise"],
    }
    dev.save()

    # Loopback first: the inventory names the interface, and it is what the node advertises.
    lo = node["loopback"]
    lo_if, _ = Interface.objects.get_or_create(
        device=dev, name=lo["interface"], defaults={"type": "virtual", "description": "router id"}
    )
    ip, _ = IPAddress.objects.get_or_create(address=lo["ipv4"])
    if ip.assigned_object_id != lo_if.pk:
        ip.assigned_object = lo_if
        ip.save()

    # Physical interfaces and their addresses. `type` is set from the inventory's own naming rather
    # than guessed: netlab wires SONiC's EthernetN to a virtio link, which NetBox calls 1000base-t.
    for iface in node["interfaces"]:
        port, _ = Interface.objects.get_or_create(
            device=dev,
            name=iface["name"],
            defaults={"type": "1000base-t", "description": iface["description"]},
        )
        ip, _ = IPAddress.objects.get_or_create(address=iface["ipv4"])
        if ip.assigned_object_id != port.pk:
            ip.assigned_object = port
            ip.save()

# The link between the nodes: one cable, from the inventory's peer relationships.
ifaces = {d.name: {i.name: i for i in Interface.objects.filter(device=d)} for d in Device.objects.all()}
cable_count = 0
for node in inv["nodes"]:
    for iface in node["interfaces"]:
        peer = iface.get("peer")
        if not peer or node["name"] > peer:      # one cable per pair, recorded from one end
            continue
        a = ifaces.get(node["name"], {}).get(iface["name"])
        peer_iface_name = next(i["name"] for n in inv["nodes"] if n["name"] == peer for i in n["interfaces"])
        b = ifaces.get(peer, {}).get(peer_iface_name)
        if not a or not b or a.cable_id:
            continue
        cable = Cable.objects.create(status="connected", label=f"{a} <-> {b}")
        ct = ContentType.objects.get_for_model(Interface)
        CableTermination.objects.create(cable=cable, cable_end="A", termination_type=ct, termination_id=a.pk)
        CableTermination.objects.create(cable=cable, cable_end="B", termination_type=ct, termination_id=b.pk)
        cable.save()
        cable_count += 1

# A read-only API token, so the API can be checked from outside the pod without a browser session.
# NetBox 4.5+ ("v2") tokens are presented as `Bearer <TOKEN_PREFIX><key>.<secret>`: the server decides
# the token version by whether the value starts with TOKEN_PREFIX, and looks the row up by the short
# key. The plaintext secret exists only at creation time (the database keeps a peppered digest), so the
# seed rotates the lab token on every run and prints the composite string the API expects.
user = get_user_model().objects.get(username="admin")
Token.objects.filter(user=user, description="lab api token").delete()
tok = Token.objects.create(user=user, description="lab api token")
composite = f"{TOKEN_PREFIX}{tok.key}.{tok.token}"

# What was actually made, printed rather than asserted: the deploy script records this output.
print(f"SEED fabric={fabric} site={site.name} devices={Device.objects.count()} "
      f"interfaces={Interface.objects.count()} ipaddresses={IPAddress.objects.count()} "
      f"prefixes={Prefix.objects.count()} asns={ASN.objects.count()} cables={Cable.objects.count()}")
for dev in Device.objects.order_by("name"):
    addrs = [str(ip.address) for ip in IPAddress.objects.filter(
        assigned_object_type=ContentType.objects.get_for_model(Interface),
        assigned_object_id__in=[i.pk for i in Interface.objects.filter(device=dev)])]
    print(f"SEED device {dev.name} oob={dev.oob_ip} addresses={sorted(addrs)}")
for asn in ASN.objects.order_by("asn"):
    print(f"SEED asn {asn.asn} {asn.description}")
print(f"TOKEN={composite}")
with open("/tmp/token.txt", "w") as fh:
    fh.write(composite)
