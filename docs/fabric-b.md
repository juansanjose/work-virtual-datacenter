# Fabric B with two spines and four leaves

The plan's second fabric, and its multi-fabric acceptance (line 196): expected BGP peers establish,
advertised routes match the inventory, cross-leaf traffic succeeds, a link failure produces observable
recovery, and restoring the configuration restores reachability.

```bash
bin/fabric-b-up.sh        # render, deploy, wait for boot, configure
bin/verify-fabric-b.sh --read-only # check sessions, routes, and all leaf pairs
bin/verify-fabric-b.sh             # also run the uplink failure exercise
```

## Topology and address plan

Spine 1 uses AS65100 and loopback `10.20.0.11`. Spine 2 uses AS65101 and loopback `10.20.0.12`.

| Leaf | ASN | Loopback | Link to spine 1 | Link to spine 2 |
|---|---|---|---|---|
| leaf1 | 65201 | `10.20.0.21/32` | `10.21.1.0/30` | `10.21.3.0/30` |
| leaf2 | 65202 | `10.20.0.22/32` | `10.21.2.0/30` | `10.21.4.0/30` |
| leaf3 | 65203 | `10.20.0.23/32` | `10.21.5.0/30` | `10.21.7.0/30` |
| leaf4 | 65204 | `10.20.0.24/32` | `10.21.6.0/30` | `10.21.8.0/30` |

Every leaf is cabled to every spine, eBGP on every link, and each node advertises its loopback. Ranges
were chosen so nothing collides with what is already running here: Fabric A is `10.0.0.0/24` and
`10.1.0.0/30`, the adopted cluster's pods are `10.233.64.0/18`, and Fabric B takes `10.20.0.0/24` for
loopbacks and eight `/30` link networks. The spine uses `.1` and the leaf uses `.2` on each link.

For Fabric B, `network/netlab/fabric-b/topology.yml` **is** the inventory: netlab consumes it and
generates the addressing, the BGP configuration and each node's config. That differs from Fabric A,
where `inventory/fabric-a.yaml` drives a separate renderer; the difference is deliberate, because this
fabric exists to prove the topology and convergence behaviour, not the rendering path.

## Original two-leaf acceptance run

The four-node results below are historical. The current read-only check covers all six nodes and every directed leaf pair.
See [the original acceptance log](evidence/fabric-b-acceptance.txt) for the recorded failure drill.

- four nodes running, a live `bgpd` on each
- all eight expected eBGP sessions Established (each leaf to both spines, each spine to both leaves)
- every node's received RIB holds every other node's loopback, which is what the inventory says it
  should: `Displayed 4 routes` on each
- `no bgp ebgp-requires-policy` present on all four (the trap that has bitten this project twice)
- cross-leaf datapath: `leaf1 10.20.0.21 -> leaf2 10.20.0.22`, 0% loss
- link failure: shutting leaf1's `Ethernet4` drops its session to spine2 to Idle within 5 s, and
  cross-leaf traffic **recovers in 1 s** over spine1; the route shows the dead path as `inactive`
- restoring the port brings the session back and traffic keeps working

## The three mechanisms this fabric had to get right

1. **`clab.name: eth1`/`eth2` on both ends of every link.** Inherited from Fabric A: without it netlab
   renders the containerlab endpoint as the SONiC port name, no `eth1` exists in the container, and the
   session sits in `Connect` while ping works.
2. **Its own management network.** netlab starts one lab per host and hardcodes `netlab_mgmt` /
   `192.168.121.0/24` for every lab, with no topology attribute to override it, so a second lab is
   refused twice: by netlab (`lab instance 'default' is already running`) and by containerlab
   (`address 192.168.121.101 is already reserved`, then `Subnet fd00:df:1ab::/64 already in use`).
   `bin/fabric-b-up.sh` therefore lets netlab render everything, rewrites only the management bridge
   name and its two subnets in the generated `clab.yml`, and deploys that with containerlab (which takes
   the lab name from the directory, so the nodes are `clab-fabricb-*`).
3. **A link failure is a port shutdown, not a veth shutdown.** Measured: `ip link set eth2 down` left
   the session `Established` for 25 s and counting, because syncd drives the port state and does not see
   the container-side veth's carrier. `ip link set Ethernet4 down` drops it to Idle in under 5 s. The
   check uses the port, and says why.

Two of my own mistakes are worth recording because both looked like fabric faults:

- the first acceptance run pinged leaf2's loopback **without a source address**, so packets left from
  leaf1's link address and leaf2 had no route back (`Network not in table` for `10.21.1.0/30`, which
  this design does not advertise). The fabric was fine; the test was wrong. Loopback-to-loopback is the
  correct reachability test and is what the check now does.
- recovery was asserted with a single ping in the same second the session dropped, which proves nothing
  either way. The check now measures convergence and reports it (1 s here).

## Not done

- **EVPN/VXLAN is not attempted.** The plan makes it conditional ("if supported by the selected SONiC
  build and netlab modules"); whether this `docker-sonic-vs` build can do VXLAN encapsulation is
  unverified, so nothing is claimed either way. The underlay is what exists.
- **The change engine does not manage Fabric B.** `vdc`, the rendering pipeline and the drift baseline
  all target `inventory/fabric-a.yaml` and Fabric A's devices. Fabric B is deployed and verified, but it
  is not under the rollout/lease/drift machinery, and making the engine multi-fabric is a real piece of
  work rather than a configuration change.
- **No redundancy for the spines themselves.** The failure drill takes out one leaf uplink. Losing a
  spine is only survivable if both remaining links carry traffic, which the drill does not test.
