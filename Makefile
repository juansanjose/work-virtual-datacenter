# virtual-datacenter targets. Everything here is a single command on purpose.
# Targets that need capacity beyond the measured headroom say so and refuse.

SHELL      := /bin/bash
FRR_TOPO   := network/lab/frr-reference.clab.yml
SONIC_TOPO := network/lab/sonic-node.clab.yml
SONIC_NODE ?= clab-vdc-sonic-sonic1
NETLAB     ?= /root/.venvs/netlab/bin/netlab
CLAB       ?= clab

.DEFAULT_GOAL := help

.PHONY: help inventory verify-frr frr-up frr-down frr-status verify-all gates

help: ## show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}'

inventory: ## re-measure the host and print the facts the plan depends on
	@echo "== RAM (the binding constraint) =="; free -h | head -2
	@echo "== VMs =="; qm list
	@echo "== storage =="; pvesm status
	@echo "== host GPU =="; nvidia-smi --query-gpu=index,name,pci.bus_id,memory.total,driver_version --format=csv
	@echo "== vfio-bound devices =="; for d in /sys/bus/pci/devices/*/driver; do \
	  case "$$(readlink -f $$d)" in *vfio-pci) echo "  $$(basename $$(dirname $$d))";; esac; done
	@echo "== adopted cluster =="; kubectl --kubeconfig /root/kube/existing-cluster.conf get nodes -o wide

frr-up: ## deploy the Fabric A FRR reference pair
	$(CLAB) deploy -t $(FRR_TOPO)

frr-down: ## remove the Fabric A FRR reference pair
	$(CLAB) destroy -t $(FRR_TOPO)

frr-status: ## show container/link state of the reference pair
	$(CLAB) inspect -t $(FRR_TOPO)

sonic-up: ## deploy the SONiC node and raise its management link post-boot
	$(CLAB) deploy -t $(SONIC_TOPO)
	./bin/sonic-mgmt-up.sh $(SONIC_NODE)

sonic-down: ## remove the SONiC node
	$(CLAB) destroy -t $(SONIC_TOPO)

netlab-up: ## deploy the netlab-owned SONiC fabric, two-stage (containers, then config)
	cd network/netlab && $(NETLAB) up || true
	./bin/netlab-wait-ready.sh
	cd network/netlab && $(NETLAB) initial
	./bin/verify-netlab-sonic-bgp.sh netlab

netlab-down: ## remove the netlab-owned fabric
	cd network/netlab && $(NETLAB) down

verify-netlab: ## assert the netlab-owned fabric exchanges routes
	./bin/verify-netlab-sonic-bgp.sh netlab

verify-sonic: ## assert the SONiC node is operational (and record what it lacks)
	./bin/verify-sonic-node.sh $(SONIC_NODE)

verify-frr: ## assert the FRR reference pair exchanges routes (session AND RIB)
	./bin/verify-frr-reference.sh

verify-all: verify-frr ## run every available assertion

gates: ## list the open compatibility/availability gates
	@echo "Open gates (see docs/inventory.md + versions.yaml):"
	@echo "  1. SONiC VS image not obtainable from this host -> Fabric A SONiC profile blocked"
	@echo "  2. RAM headroom 8.5-10 GiB while VMs 101/102 hold 96 GiB -> no new lab cluster yet"
	@echo "  3. k8s-w1 NotReady (holds T4 #1)"
	@echo "  4. adopted cluster has no StorageClass"
	@echo "  5. mlx5 exists only inside VM 102 -> no host-side RoCE endpoint"
