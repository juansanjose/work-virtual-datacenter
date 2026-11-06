# Go rollout orchestration: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

## Apply and remove a small prefix

Read the [rendering lab](../jinja2/lab.md) for a scratch render and manifest inspection. This exercise changes s1. First inspect both configurations and the peer route and verify `10.10.0.0/24` is absent.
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

During a lab window, `make vdc-drill` deliberately breaks the canary session. The Make target requires the expected rollback exit code; independently run `make verify-netlab` afterward.
`make verify-python` changes s2 and tests that the Netmiko SSH adapter converges it and agrees with Go.
These tests need a clean intended baseline and no competing writer.

For artifact-backed changes, use `vdc change-from-artifact` with an explicit `--out` path and inspect it
before submitting. Provenance checks refuse tampered bytes, unknown devices and extra commands outside the
reviewed configuration. Signed deployment exercises are `make verify-deploy` and `make verify-lease`;
both are mutation drills, not health checks. There is no live GitHub webhook receiver in this repo.

Delete `/tmp/vdc-tutorial-withdraw.yaml` when finished; the rendering lab owns its separate scratch directory.
Do not restore tracked files over someone else's work. [Rollout details](../../rollout.md) ·
[Deployment checks](../../deployment.md) · [Python adapter](../../python-adapter.md) · [Project index](../README.md)
