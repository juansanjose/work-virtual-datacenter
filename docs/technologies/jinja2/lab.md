# Jinja2 configuration rendering: hands-on lab

Read the [article](article.md) and [connection setup](../connections.md). Commands run on `r640` from `/root/work/virtual-datacenter`, unless stated otherwise. Check [the dated validation record](../../validation-2026-11-06.md) for observed results and unresolved limits.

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



Cleanup: remove only the scratch directory created above with `rm -r -- "$render_dir"` after inspecting it. The script does not change devices.
