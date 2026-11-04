# The fabric, reachable from a pod

Phase 2 asks for the lab fabric to be connected to the Kubernetes nodes with "every bridge and route"
documented. This is that connection, as it exists on servidor.

## The two networks, and the one device on both

| Network | Bridge / interface | Addresses |
|---|---|---|
| Cluster LAN (VMs 100-102, and the host) | `vmbr0` | host `192.168.1.36/24`; nodes `192.168.1.60` (cp1), `.61` (w1), `.62` (w2) |
| Fabric management (containerlab `netlab_mgmt`) | `br-bbebb6757296` | host `192.168.121.1/24`; `s1` `eth0 192.168.121.101`, `s2` `eth0 192.168.121.102` |
| Fabric loopbacks (inside the SONiC nodes) | `lo` in each container | `s1 10.0.0.1/32`, `s2 10.0.0.2/32` |
| Cluster pod network (Calico) | — | `10.233.64.0/18`, node pod CIDRs under `10.233.x.0/24` |

The host is the only device with a foot in both networks, so it is the router between them. Nothing
else changed: no node interface was moved, and no management address was put into a container
namespace.

## The routes

Installed by `bin/connect-fabric-to-cluster.sh` (idempotent, `ip route replace`):

| Where | Route | Why |
|---|---|---|
| host | `10.0.0.1/32 via 192.168.121.101` | the fabric's loopbacks are only reachable through the node that owns them |
| host | `10.0.0.2/32 via 192.168.121.102` | same, second node |
| each cluster node | `10.0.0.0/24 via 192.168.1.36` | pods and the node itself hand fabric traffic to the host |

The script reads each node's loopback (`show ip route connected`, the `/32` it considers its own) and
its management address from the device, so the routes follow the fabric rather than a second copy of
the addressing that can drift.

## Why both halves are needed

A pod's traffic that leaves the cluster is masqueraded by Calico to its **node's** address. So the
fabric answers the node, not the pod. The node route gives the pod's traffic a way out; the host routes
give the fabric a way to the loopbacks; and the masquerade gives the reply a way back. Installing only
the host half produces a black hole that looks like a fabric fault.

## Verify it

```bash
./bin/connect-fabric-to-cluster.sh netlab            # installs the routes, then proves them with a pod
./bin/connect-fabric-to-cluster.sh netlab --verify    # prove only
```

It reports each node's addresses, installs both halves, runs a pod, and pings both loopbacks from
inside it. Expected: `fabric-to-cluster link: OK`.

## What this does and does not establish

**Does:** a pod on any node can reach the fabric nodes' own addresses, and the path is documented end
to end. That is the prerequisite for exercising BGP from inside the cluster.

**Does not:** the cluster does not *learn* fabric routes. These are static routes on the nodes; the
fabric's own BGP announcements stay inside the fabric. A GoBGP (or FRR) speaker pod peering with `s1`
and receiving its prefixes is the next step, and it needs a new neighbour on the fabric side, which
means changing the netlab topology and redeploying it, not editing a container.

**Also:** only the loopbacks are routed. The fabric's inter-node link (`10.1.0.0/30`) and anything
advertised across it are not reachable from pods, because nothing routes that prefix toward a fabric
node.

## Durability

Boot-time installation is `platform/systemd/vdc-fabric-routes.service` (`--no-verify`, restarts until
the fabric is up). Without that unit the routes are runtime state and a host reboot drops the link;
the script is safe to re-run at any time.
