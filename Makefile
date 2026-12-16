# virtual-datacenter targets. Everything here is a single command on purpose.
# Targets that need capacity beyond the measured headroom say so and refuse.

SHELL      := /bin/bash
FRR_TOPO   := network/lab/frr-reference.clab.yml
SONIC_TOPO := network/lab/sonic-node.clab.yml
SONIC_NODE ?= clab-vdc-sonic-sonic1
NETLAB     ?= /root/.venvs/netlab/bin/netlab
GO         ?= /usr/local/go/bin/go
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
	cd network/netlab && $(NETLAB) up --no-config
	$(MAKE) netlab-configure

.PHONY: netlab-configure
netlab-configure:
	./bin/netlab-wait-ready.sh --before-config
	cd network/netlab && $(NETLAB) initial
	cd network/netlab && $(NETLAB) config operator-ssh   # operator SSH access; see the comment below
	./bin/verify-netlab-sonic-bgp.sh netlab
# Why the explicit 'netlab config operator-ssh' step: the nodes carry `config: [ operator-ssh ]`,
# which records the intent in the topology, but measured on 2026-11-04 'netlab initial' skipped the
# config stage on an already-deployed lab (admin's groups came back unchanged) while
# 'netlab config operator-ssh' applied it. Without this step a redeploy leaves an operator account
# that exists and cannot drive vtysh -- exactly the state this template was written to fix.

fabric-redeploy: netlab-down netlab-up ## the ONLY supported way to restart a SONiC node
# Why this exists instead of a stop/start target: measured on 2026-11-04, a stopped and
# restarted SONiC container comes back with PID 1 = bash and no daemons at all (SONiC's
# services are started by containerlab's exec path, not by the image's CMD), and the
# containerlab veth endpoints are destroyed with the container, so the wire between the
# switches is gone. Reviving it by hand brings back vtysh but not the fabric link: the
# container has no eth1 and the host has no peer veth. Redeploy the lab.

netlab-down: ## remove the netlab-owned fabric
	cd network/netlab && $(NETLAB) down

verify-netlab: ## assert the netlab-owned fabric exchanges routes
	./bin/verify-netlab-sonic-bgp.sh netlab

verify-sonic: ## assert the SONiC node is operational (and record what it lacks)
	./bin/verify-sonic-node.sh $(SONIC_NODE)

verify-frr: ## assert the FRR reference pair exchanges routes (session AND RIB)
	./bin/verify-frr-reference.sh

build: ## build the vdc CLI
	$(GO) build -o bin/vdc ./cmd/vdc

test-go: ## run the Go unit tests (rollout engine, device driver parsing)
	$(GO) test ./...

vdc-status: build ## report live fabric state, read from the inventory
	./bin/vdc fabric status --inventory inventory/fabric-a.yaml

vdc-dryrun: build ## validate a change and check its assertions, applying nothing
	./bin/vdc rollout --change changes/add-prefix.yaml --dry-run

vdc-rollout: build ## roll out the add-prefix change to Fabric A (canary first)
	./bin/vdc rollout --change changes/add-prefix.yaml

vdc-drill: build ## failed-canary drill: must roll back and leave the fabric healthy
	./bin/vdc rollout --change changes/drill-canary-breaks-session.yaml; \
	  rc=$$?; test "$$rc" -eq 2 || exit 1; \
	  ./bin/vdc fabric status --inventory inventory/fabric-a.yaml

verify-all: verify-frr verify-netlab verify-vm102 ## run the read-only baseline checks (not destructive acceptance drills)

.PHONY: verify-vm102
verify-vm102: ## check adopted node health, VM102 sizing and host headroom
	./bin/verify-vm102.sh

temporal-dev: ## start the Temporal dev server with file-backed SQLite on lab-ssd
	./bin/temporal-dev.sh

worker: build ## run the Temporal worker (the only process that touches devices)
	./bin/vdc worker --inventory inventory/fabric-a.yaml

vdc-submit: build ## submit a change as a Temporal workflow (durable idempotency key)
	./bin/vdc submit --change changes/add-prefix.yaml

vdc-submit-drill: build ## submit the failing-canary drill as a workflow
	./bin/vdc submit --change changes/drill-canary-breaks-session.yaml --verify-window 120s

temporal-history: ## show the recorded workflow history (the durable evidence)
	temporal workflow list --limit 10
	temporal workflow show --workflow-id vdc-rollout:fabric-a/advertise-10.10.0.0-24 | tail -25

events-tail: build ## consume the durable event stream (acks what it prints)
	./bin/vdc events tail --idle-timeout 20s

deploy-worker: build ## rebuild AND restart the worker (make build alone leaves the OLD binary running)
	systemctl restart vdc-worker.service
	@sleep 3
	@printf 'worker: %s\n' "$$(systemctl is-active vdc-worker.service)"
	@journalctl -u vdc-worker -n 2 --no-pager | tail -2
# Why this target exists: the worker owns the activities, so it owns the comparison
# rule used to verify a restore. Measured on 2026-11-04: 'make build' without a restart
# left the previous binary in the service, which reported six FRR-owned lines as
# 'unexpected' after a restore, treated a successful restore as failed, and quarantined
# a healthy device after three attempts. Build and restart belong together.

react: build ## react to drift events: bounded remediation, ack only after handoff
	./bin/vdc react --idle-timeout 90s --cooldown 5s

render: ## render device configuration from the inventory into artifacts/ and intended state
	/root/.venvs/netlab/bin/python network/ansible/render.py --inventory inventory/fabric-a.yaml \
		--out artifacts --intended-dir /srv/vdc/intended --install

render-check: ## exit 2 if the artifacts are stale relative to the inventory
	/root/.venvs/netlab/bin/python network/ansible/render.py --inventory inventory/fabric-a.yaml \
		--out artifacts --check

verify-render: ## prove determinism, validation, diffs and that the render matches the fabric
	./bin/verify-render.sh

verify-python: ## prove the Python device adapter reaches the devices and agrees with the Go side
	./bin/verify-python-adapter.sh

verify-deploy: ## prove the merge-triggered entry point: refusals, a deployment, and a replay
	./bin/verify-deploy.sh

verify-lease: ## prove the fabric lease: refusal without device contact, overlap, takeover
	./bin/verify-lease.sh

verify-storage: ## prove cluster claims are backed by the Proxmox pool (needs the adopted cluster)
	./bin/verify-storage.sh

deploy-event: build ## deploy from a webhook event (needs --event/--signature; see docs/deployment.md)
	@echo "usage: ./bin/vdc deploy --event EVENTS.json --signature-file SIG --secret-file /srv/vdc/webhook-secret [--dry-run] [--json]"

change-from-artifact: build ## generate a change file from the rendered artifact manifest
	./bin/vdc change-from-artifact --manifest artifacts/fabric-a/manifest.json

quarantine-list: build ## devices taken out of automatic remediation
	./bin/vdc quarantine list

drift-capture: build ## record the current running config as the intended baseline
	./bin/vdc drift capture

drift-check: build ## compare running vs intended; publish drift events if any
	./bin/vdc drift check --publish || true

netbox-up: ## deploy NetBox and load inventory/fabric-a.yaml into it, then read it back over the API
	./bin/deploy-netbox.sh --seed

nautobot-up: ## the same for the second inventory profile (Nautobot)
	./bin/deploy-nautobot.sh --seed

peering-manager-up: ## the third profile: routing policy and peer data (Peering Manager)
	./bin/deploy-peering-manager.sh

fabric-b-up: ## Fabric B: two spines, four leaves, eBGP, its own management network
	./bin/fabric-b-up.sh

inventory-reverse: ## NetBox -> inventory/fabric-a.yaml: check agreement, or --write it
	./bin/netbox-to-inventory.sh --check

verify-inventory-reverse: ## prove the reverse path both ways: edit NetBox, see the check fail, write, revert
	./bin/verify-inventory-reverse.sh

verify-fabric-b: ## Fabric B acceptance: sessions, RIB, cross-leaf traffic, a link failure and its recovery
	./bin/verify-fabric-b.sh

rdma-inventory: ## read-only: RDMA modules per kernel, devices and tools, loading nothing
	./bin/rdma-inventory.sh

rdma-soft-roce: ## soft-RDMA on two guests, and verbs traffic between them (emulation, no perf claims)
	./bin/rdma-soft-roce.sh up

rdma-soft-roce-down: ## remove the rxe endpoints
	./bin/rdma-soft-roce.sh down

verify-fabric-b-spine-loss: ## Fabric B: lose a whole spine and get it back, with the datapath asserted
	./bin/verify-fabric-b-spine-loss.sh

verify-fabric-b-evpn: ## Fabric B: VNI 100 over EVPN/VXLAN, with the negative control first
	./bin/verify-fabric-b-evpn.sh

fabric-b-down: ## tear Fabric B down by container name, never via clab.yml
	@# Deliberately not `containerlab destroy -t clab.yml`: netlab regenerates that file with its default
	@# management network (netlab_mgmt), which is Fabric A's, and a destroy would take that bridge with it.
	docker rm -f clab-fabricb-spine1 clab-fabricb-spine2 clab-fabricb-leaf1 clab-fabricb-leaf2 2>&1 | tail -4
	docker network rm fabricb_mgmt 2>&1 | tail -1

netbox-inventory: ## derive the fabric inventory from NetBox, the source of truth, into artifacts/netbox/
	./bin/netbox-inventory.sh

verify-netbox-source: ## prove NetBox can drive the change engine (derived == fixture, artifacts identical, positive control)
	./bin/verify-netbox-source.sh

render-from-netbox: netbox-inventory ## install the intended state from NetBox rather than from the YAML fixture
	/root/.venvs/netlab/bin/python network/ansible/render.py --inventory artifacts/netbox/inventory.json \
		--out artifacts/netbox-render --intended-dir /srv/vdc/intended --install

nautobot-inventory: ## derive the same inventory from the Nautobot profile, for comparison
	./bin/nautobot-inventory.sh

verify-inventory-agreement: ## prove the two profiles agree, with a positive control that makes them disagree
	./bin/verify-inventory-agreement.sh

peering-manager-sessions: ## derive the fabric's BGP sessions from Peering Manager into artifacts/peering-manager/
	./bin/peering-manager-sessions.sh

verify-peering-manager: ## does Peering Manager drive the fabric, or only describe it? (12 checks)
	./bin/verify-peering-manager-source.sh

acceptance-inference: ## use case 2 end to end: submit, serve, scale, refuse, restart, delete (22 checks)
	tests/acceptance/inference-capacity/run.sh

acceptance-inference-ray: ## the same contract served by Ray Serve through KubeRay (13 checks)
	tests/acceptance/inference-capacity/ray.sh

acceptance-inference-latency: ## a declared p95 objective, measured and enforced (9 checks, one model load)
	tests/acceptance/inference-capacity/latency.sh

acceptance-inference-failure: ## deletion mid-failure, a failed teardown, and a live CRD upgrade (13 checks, fast)
	tests/acceptance/inference-capacity/failure-and-upgrade.sh

acceptance-redfish: ## Phase 5: a Redfish request changes the guest, and the endpoint does not lie (18 checks)
	tests/acceptance/virtual-baremetal/redfish.sh

redfish-up: ## run the Redfish endpoint from the working tree (the systemd unit runs the same binary)
	./bin/vdc redfish serve -namespace virtual-baremetal -listen :9100 -credentials /srv/vdc/virtual-baremetal/redfish-credentials

acceptance-lifecycle: ## Phase 5: the host lifecycle, health gating, drain and repair (22 checks)
	tests/acceptance/virtual-baremetal/lifecycle.sh

hosts: ## the host lifecycle records
	./bin/vdc host list

inference-up: ## deploy vLLM on the T4, prove inference, kill the worker, prove it comes back
	./bin/inference-backend-up.sh

inference-down: ## remove the inference namespace and everything in it
	-kubectl delete namespace inference --wait=false

verify-retirement: ## audit the retirement archive against this host (read-only, 61 checks)
	./bin/verify-retirement.sh

retire-labs: ## what would be destroyed and what is refused; nothing is deleted without --apply
	./bin/retire-labs.sh

gates: ## list the open compatibility/availability gates
	@echo "Open gates (see docs/inventory.md + versions.yaml):"
	@echo "  RAM: adopted workers have 72 GiB assigned; see docs/vm102-recovery.md for the peak budget"
	@echo "  Physical RDMA: mlx5 is passed through to VM102; hardware verbs remain unverified"
	@echo "  Hedgehog is API-only; RDMA is software emulation; see docs/technologies/README.md"
	@echo "  Built: Fabric A/B, NetBox, Nautobot and Peering Manager; see docs/plan-status.md"
	@echo "  Historical test results are in docs/evidence/; current results are in docs/validation-2026-11-06.md"

.PHONY: hedgehog-up hedgehog-down verify-hedgehog
hedgehog-up: ## install Hedgehog API/controller with Helm into the existing cluster
	./bin/deploy-hedgehog.sh

verify-hedgehog: ## verify the native controller and admission API, with no datapath claim
	./bin/verify-hedgehog.sh

hedgehog-down: ## remove Hedgehog runtime; retain its CRDs and fabric objects
	./bin/undeploy-hedgehog.sh
