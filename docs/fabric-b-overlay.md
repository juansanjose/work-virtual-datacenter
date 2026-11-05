# Fabric B: losing a spine, and an EVPN/VXLAN overlay

`docs/fabric-b.md` is about building and configuring the fabric. This is about the two properties that
`plan-status.md` listed as unverified, both of which now have evidence rather than an open question:

1. **losing a whole spine**, which is the failure a two-spine design exists to survive (the base acceptance
   only drops one leaf uplink);
2. **EVPN/VXLAN**, where the question was whether this SONiC VS build encapsulates at all.

    bin/verify-fabric-b-spine-loss.sh    28 checks
    bin/verify-fabric-b-evpn.sh          30 checks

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

Behind each VNI there is a **host**, in its own network namespace on the node with a veth into the bridge.
That is not decoration: without a host the overlay only ever demonstrates type-3 IMET, which is the VTEPs
talking about VTEPs. Same-namespace veths would not do either, because with both ends inside the node's
namespace the traffic never leaves the node and the tunnel goes untested.

**The order matters, and the run makes it part of the test.** The hosts and SVIs are created and then the ping
is tried *before* any EVPN exists: it fails, 100% loss, and leaf1 knows zero remote VTEPs. That negative
control is what makes the later success mean something. Without it a working ping could have been the
underlay, a stale neighbour entry, or anything else.

What the run then asserts: the EVPN session is Established, both type-3 IMET routes are present (leaf1's own
and leaf2's), each leaf lists VNI 100 with one remote VTEP, host-to-host traffic now crosses at about 1 ms,
the two SVIs work as well, leaf1's forwarding database has leaf2's VTEP as a remote destination, and there are
**type-2 routes**: the hosts' MACs are advertised, in both directions (leaf2 has a type-2 route for leaf1's
host MAC). Then it removes everything, namespaces included, and shows the underlay unchanged.

**A trap worth stating, because it made the first version of this check wrong.** The type-2 routes on this
build are **MAC-only**:

    *>  [2]:[0]:[48]:[52:75:6c:17:72:75]

No `[32]:[<ip>]` component. So a check that asks the peer for a route naming the host's *address* finds
nothing and reports a working overlay as broken, which is what the first version did. The same applies to the
forwarding database: the peer's MAC appears with `extern_learn`, because it was learned over the tunnel, so a
check looking for `permanent` fails on a working overlay too.

Building the overlay with `ip link` rather than through SONiC's configuration database is deliberate: on this
image the front-panel ports are kernel netdevs, so the VXLAN device sits alongside them where the dataplane
forwards, and the experiment is four `ip link del` commands from gone. It is also why nothing here should be
read as a supported SONiC overlay configuration.

## What is still not shown

The hosts are namespaces with a veth and an address, not workloads: no ARP suppression, no anycast gateway, no
multi-VNI, no EVPN multihoming (no ESI/all-active), and no BUM replication beyond a single remote VTEP. The
overlay does not interact with the underlay failure above: each was tested alone, not together.
