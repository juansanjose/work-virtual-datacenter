#!/usr/bin/env bash
# Bring Fabric B up, in one command, and leave it configured.
#
#   bin/fabric-b-up.sh
#
# Why this is a script and not three netlab commands: netlab starts one lab per host and hardcodes its
# management network (`netlab_mgmt`, 192.168.121.0/24) for every lab it starts, with no topology
# attribute to override it. Fabric A already occupies 192.168.121.101/102 there, so a second lab is
# refused twice over:
#
#   netlab up    -> "It looks like the lab instance 'default' is already running in directory ..."
#   containerlab -> "Node spine1: address 192.168.121.101 is already reserved in 192.168.121.0/24"
#                   "Subnet fd00:df:1ab::/64 already in use by Docker network netlab_mgmt"
#
# So: let netlab render the topology (it does the addressing, BGP and per-node config generation), then
# rewrite the two management-network facts in its generated clab.yml, deploy that with containerlab
# (which has no such single-lab restriction, and takes the lab name from the directory), and finally let
# netlab push the configuration into the running nodes.
#
# The rewrite is deliberate and bounded: it changes only the management bridge name and its two
# subnets. Links, loopbacks, ASNs and BGP sessions are exactly what topology.yml says.
set -euo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DIR="$REPO/network/netlab/fabric-b"
export PATH=/root/.venvs/netlab/bin:$PATH
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"

say() { printf '  %s\n' "$*"; }
NODES=(clab-fabricb-{spine1,spine2,leaf1,leaf2,leaf3,leaf4})

cd "$DIR" || exit 1

say "rendering the topology with netlab (addressing, BGP, per-node configuration)"
netlab create >/dev/null || { say "netlab create failed; run it by hand to see why"; exit 1; }

say "giving Fabric B its own management network in the generated clab.yml"
python3 - <<'PY'
import pathlib, re
p = pathlib.Path("clab.yml"); t = p.read_text()
before = re.search(r"network: (\S+)", t).group(1)
t = t.replace("network: netlab_mgmt", "network: fabricb_mgmt")
t = t.replace("ipv4-subnet: 192.168.121.0/24", "ipv4-subnet: 192.168.122.0/24")
t = t.replace("ipv6-subnet: fd00:df:1ab::/64", "ipv6-subnet: fd00:df:1ac::/64")
t = t.replace("192.168.121.", "192.168.122.")
p.write_text(t)
print(f"  management network {before} -> fabricb_mgmt, 192.168.122.0/24, fd00:df:1ac::/64")
PY

linked=true
for node in "${NODES[@]}"; do
  ports=(eth1 eth2)
  [[ $node != clab-fabricb-spine* ]] || ports+=(eth3 eth4)
  if ! docker exec "$node" sh -c '
    for port do
      test -e "/sys/class/net/$port" || exit 1
    done
  ' sh "${ports[@]}" >/dev/null 2>&1; then
    linked=false
    break
  fi
done
if "$linked"; then
  say "all six nodes have their fabric links; skipping the deploy"
else
  say "deploying with containerlab to rebuild missing links"
  containerlab deploy --reconfigure -t clab.yml
fi

say "waiting for the nodes to be fully booted"
"$REPO/bin/netlab-wait-ready.sh" --before-config "${NODES[@]}" 2>&1 | tail -3 | sed 's/^/  /'

say "pushing the configuration"
netlab initial
"$REPO/bin/netlab-wait-ready.sh" "${NODES[@]}"

say "acceptance: bin/verify-fabric-b.sh"
