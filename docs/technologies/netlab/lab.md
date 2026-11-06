# netlab: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

## Fabric A through netlab

```bash
make verify-netlab
./bin/vdc fabric status --inventory inventory/fabric-a.yaml
docker exec clab-netlab-s1 vtysh -c 'show bgp ipv4 unicast'
docker exec clab-netlab-s2 vtysh -c 'show bgp ipv4 unicast'
```

Expect s1 and s2 to peer across `10.1.0.0/30`, learn the other loopback (`10.0.0.1/32`, `10.0.0.2/32`),
and reach it. The readiness check uses the actual bgpd process: this SONiC image can have a working
bgpd while its supervisor entry says STOPPED.

Read `network/netlab/topology.yml` and `inventory/fabric-a.yaml` and locate the same device, ASN, peer
address and loopback in both. Explain which is topology ownership and which drives the custom engine.

If this lab needs recreation, use `make fabric-redeploy` during a lab window. It destroys/recreates
Fabric A. A raw `docker restart` does not reliably recreate SONiC daemons and containerlab links.
Run `make verify-netlab` and inspect drift afterward. No restart is part of the basic tutorial.


## Fabric B through netlab

```bash
for node in spine1 spine2 leaf1 leaf2; do
  docker exec "clab-fabricb-$node" vtysh -c 'show bgp ipv4 unicast summary'
done
docker exec clab-fabricb-leaf1 ping -I 10.20.0.21 -c 3 -W 2 10.20.0.22
```

Expect each node's two peers Established with received prefixes and a successful leaf-loopback ping.
The source loopback matters: link-address return routes are not advertised throughout this design.

Advanced exercises change links and restore them; run separately with no other fabric writer:

```bash
make verify-fabric-b
make verify-fabric-b-spine-loss
make verify-fabric-b-evpn
```

The first interrupts an uplink; the second interrupts a spine's links; the third creates an EVPN/VXLAN
exercise with test namespaces, proves a negative control, then removes its overlay. Their final summaries
must report zero failures. A trap attempts cleanup, but inspect link/session health after an interrupted
run. This is functional virtual networking, not physical switch or RDMA performance.


## Reach Fabric A from Kubernetes

```bash
bin/connect-fabric-to-cluster.sh netlab --verify
```

This creates a temporary test pod and checks both Fabric A loopbacks; it does not install routes in
verify mode. Expect `fabric-to-cluster link: OK`. A failure can be a missing node/host route, not broken
BGP. Inspect [the documented route path](../../fabric-cluster-link.md); do not substitute routes from another
fabric. The node routes are runtime state: a node reboot can remove them while the host oneshot service still reports active. In that case, `bin/connect-fabric-to-cluster.sh netlab` reinstalls only the project’s routes and runs the probe. Verify mode removes its test pod on its normal path; inspect for leftovers if interrupted.

[Fabric B details](../../fabric-b.md) · [Overlay details](../../fabric-b-overlay.md) · [Project index](../README.md)
