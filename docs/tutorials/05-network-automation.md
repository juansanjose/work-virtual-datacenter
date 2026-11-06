# Render and roll out a network change

Run [the connection setup](00-start.md) and [Fabric A checks](01-network-fabrics.md) first. The automation
chain is inventory, rendered configuration, change file, canary device, peer verification, remaining devices
and final verification. The code is in `cmd/vdc`, `internal/workflow`, `internal/devices` and `internal/deploy`.

## Check code and artifacts without changing switches

```bash
GOMAXPROCS=2 GOMEMLIMIT=1GiB /usr/local/go/bin/go test -p 1 ./...
make render-check
./bin/vdc drift check
./bin/vdc lock list
./bin/vdc quarantine list
```

Go tests use fakes/fixtures and do not contact live switches. Reduced build parallelism limits pressure;
GOMEMLIMIT is a Go GC target, not a hard memory cap. `render-check` compares inventory with artifacts.
A byte-metadata refresh advisory is different from a data change reported as stale. Drift compares devices
with `/srv/vdc/intended`, not directly with NetBox. Do not capture a new baseline merely to make drift green.

To inspect a fresh render without replacing the intended baseline:

```bash
render_dir=$(mktemp -d /tmp/vdc-tutorial-render.XXXXXX)
/root/.venvs/netlab/bin/python network/ansible/render.py \
  --inventory inventory/fabric-a.yaml --out "$render_dir"
cat "$render_dir/fabric-a/s1.conf"
cat "$render_dir/fabric-a/manifest.json"
```

The manifest records input provenance and artifact hashes. `make render` is a different operation: it writes
tracked artifacts and installs intended state. `make verify-render` also rebuilds/restarts the worker,
temporarily edits the inventory and writes intended state; reserve it for an isolated lab session.

## Apply and remove a small prefix

This exercise changes s1. First inspect both configurations and the peer route and verify `10.10.0.0/24` is absent.
If it appears in either place, stop: this cleanup would remove pre-existing configuration.

```bash
docker exec clab-netlab-s1 vtysh -c 'show running-config' | grep -F '10.10.0.0/24'
docker exec clab-netlab-s2 vtysh -c 'show bgp ipv4 unicast 10.10.0.0/24'
cat changes/add-prefix.yaml
./bin/vdc rollout --change changes/add-prefix.yaml --dry-run
./bin/vdc rollout --change changes/add-prefix.yaml
docker exec clab-netlab-s2 vtysh -c 'show bgp ipv4 unicast 10.10.0.0/24'
```

Dry run validates the change; it does not apply it or prove the future route will be advertised. The real
rollout installs a static blackhole route and advertises it. Pass means the peer learns the prefix and the
sessions remain Established. Expect drift while this temporary change differs from the baseline.

Create an explicit cleanup change, then apply it:

```bash
cat > /tmp/vdc-tutorial-withdraw.yaml <<'YAML'
id: fabric-a/tutorial-withdraw-10.10.0.0-24
description: Remove only the prefix added by this tutorial
steps:
  - device: s1
    commands:
      - configure terminal
      - router bgp 65001
      - address-family ipv4 unicast
      - no network 10.10.0.0/24
      - exit-address-family
      - exit
      - no ip route 10.10.0.0/24 blackhole
      - end
      - write memory
assertions:
  - {device: s1, kind: bgp-established, peer: 10.1.0.2}
  - {device: s2, kind: bgp-established, peer: 10.1.0.1}
rollbackAssertions:
  - {device: s1, kind: bgp-established, peer: 10.1.0.2}
  - {device: s2, kind: bgp-established, peer: 10.1.0.1}
YAML
./bin/vdc rollout --change /tmp/vdc-tutorial-withdraw.yaml
sleep 3
docker exec clab-netlab-s2 vtysh -c 'show bgp ipv4 unicast 10.10.0.0/24'
./bin/vdc drift check
make verify-netlab
```

The final prefix lookup should report no route, drift should be clean, and sessions/traffic should pass.
The cleanup change asserts sessions; the separate lookup tests withdrawal. A failed rollout can return 2
with rollback attempted; read its result and recheck the fabric rather than treating exit 2 as success.

## Try rollback and the other transport

During a lab window, `make vdc-drill` deliberately breaks the canary session. Read its exit message and
independently run `make verify-netlab` afterward: the Make target itself can mask the drill's exit code.
`make verify-python` changes s2 and tests that the Netmiko SSH adapter converges it and agrees with Go.
These tests need a clean intended baseline and no competing writer.

For artifact-backed changes, use `vdc change-from-artifact` with an explicit `--out` path and inspect it
before submitting. Provenance checks refuse tampered bytes, unknown devices and extra commands outside the
reviewed configuration. Signed deployment exercises are `make verify-deploy` and `make verify-lease`;
both are mutation drills, not health checks. There is no live GitHub webhook receiver in this repo.

Delete only the scratch render directory and `/tmp/vdc-tutorial-withdraw.yaml` you created when finished.
Do not restore tracked files over someone else's work. [Rollout details](../rollout.md) ·
[Deployment checks](../deployment.md) · [Python adapter](../python-adapter.md) · [Project index](README.md)
