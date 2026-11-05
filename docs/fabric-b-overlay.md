# Fabric B: losing a spine, and an EVPN/VXLAN overlay

`docs/fabric-b.md` is about building and configuring the fabric. This is about the two properties that
`plan-status.md` listed as unverified, both of which now have evidence rather than an open question:

1. **losing a whole spine**, which is the failure a two-spine design exists to survive (the base acceptance
   only drops one leaf uplink);
2. **EVPN/VXLAN**, where the question was whether this SONiC VS build encapsulates at all.

    bin/verify-fabric-b-spine-loss.sh    28 checks
    bin/verify-fabric-b-evpn.sh          22 checks

Both leave the fabric as they found it, and both print their run in `docs/evidence/fabric-b-spine-loss-and-evpn.txt`.

## Losing a spine

spine1 is removed by shutting the ports on both leaves that face it, which drops the link on both ends at once
because they are veth pairs. The alternative, stopping the container, costs a SONiC boot and its configuration,
and the point is not to test container startup.

The run asserts, in order: the baseline (four nodes, eight sessions, cross-leaf traffic), that only the two
sessions to spine1 fall while both sessions to spine2 stay up carrying prefixes, that cross-leaf traffic
survives and its path moves to the spine2 link address, that no route still points at spine1's link address,
that spine2 holds both leaves' loopbacks, and finally that restoring the ports brings the sessions back **and**
the BGP table has both paths again.

The evidence that the flap was real is the uptime: after restoration leaf1's session to spine1 reads
`00:00:11` while its session to spine2 reads `07:07:00`. A test that only counted sessions would pass on a
fabric where nothing had happened.

One check was tightened while writing this. Immediately after the session returns the prefix count is still
0, and "Established" was satisfied by that. It now waits for the prefix count to come back, and reports the
number (2 and 3, the baseline).

## The overlay

VNI 100 is built on both leaves: a VXLAN device sourced from the loopback, a bridge, and an SVI per leaf
(`192.168.100.1` and `.2`). Then BGP EVPN is configured between the leaves over their loopbacks (eBGP with
multihop, since the leaves are in different autonomous systems and reach each other through the spines) with
`advertise-all-vni`.

**The order matters, and the run makes it part of the test.** The SVIs are created and then the ping is tried
*before* any EVPN exists: it fails, 100% loss, and leaf1 knows zero remote VTEPs. That negative control is
what makes the later success mean something. Without it a working ping could have been the underlay, a stale
neighbour entry, or anything else.

What the run then asserts: the EVPN session is Established, both type-3 IMET routes are present (leaf1's own
and leaf2's), each leaf lists VNI 100 with one remote VTEP, the ping now succeeds at about 0.7 ms, and leaf1's
forwarding database has leaf2's VTEP as a remote destination. Then it removes everything and shows the
underlay sessions and forwarding unchanged.

Building the overlay with `ip link` rather than through SONiC's configuration database is deliberate: on this
image the front-panel ports are kernel netdevs, so the VXLAN device sits alongside them where the dataplane
forwards, and the experiment is four `ip link del` commands from gone. It is also why nothing here should be
read as a supported SONiC overlay configuration.

## What is still not shown

No hosts behind the VNIs, so no type-2 MAC/IP route is exercised: what is proven is the type-3 IMET path and
the datapath across it. No anycast gateway, no multi-VNI, no EVPN multihoming. And the overlay does not
interact with the underlay failure above: each was tested alone, not together.
