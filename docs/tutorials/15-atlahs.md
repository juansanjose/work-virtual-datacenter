# Inspect and test the ATLAHS simulator

Run [the connection setup](00-start.md) first. ATLAHS converts recorded application traces into workloads
for network simulation backends such as LogGOPSim and htsim. Simulation can describe many ranks/GPUs while
running on CPUs; those ranks are not physical GPUs allocated by Kubernetes.

The source pin, adapted container build and component build exist. The full quick-test reproduction is
unfinished: the recorded bounded run was OOM-killed at 8 GiB even though upstream returned zero. The wrapper
now checks the container's OOM flag as well as exit status. Treat this as experimental work, not a passing
benchmark or a working cluster Job.

## Inspect the inputs and last outcome

```bash
cat simulation/atlahs/README.md
cat /srv/vdc/atlahs-quick-test.verdict
tail -n 30 /srv/vdc/atlahs-quick-test-run.log
tail -n 30 /srv/vdc/atlahs-quick-test.log
git -C /srv/vdc/vendor/atlahs rev-parse HEAD
git -C /srv/vdc/vendor/atlahs submodule status --recursive
```

Expect pin `fb51a99f908e550318056ebb3e084f3d2fff55bd`. Leading `+`, `-` or `U` in submodule status means
an off-pin, uninitialized or conflicted entry. A missing verdict or an invocation in a log does not
establish a completed simulation. Earlier scripts were overwritten during a running attempt, producing
a later shell parse error; keep long-running scripts unchanged and use a separate checkout for edits.

## Test the wrapper without running a simulation

```bash
python3 tests/atlahs_checks.py
```

These isolated regressions mock external tools. They test source-pin/submodule refusal, cached artifact
handling and rejecting a container OOM despite zero exit. Pass means those wrapper behaviors work;
it does not mean a simulation ran.

## Inspect the smaller case study helper

`bin/atlahs-case-study.sh` is a newer alternative that runs the paired LogGOPSim/htsim case study
instead of starting with the full quick test's large AI case. Read it before choosing a new attempt:

```bash
sed -n '1,160p' bin/atlahs-case-study.sh
```

It has the same default 8 GiB/four-CPU cap and writes its own log/verdict and simulator artifacts. Judge
all per-step exits, the final failure count and Docker OOM state; an `exit: 0` field in a verdict file alone
is not a passing result. This helper being present does not establish a completed comparison. Preserve
its current logs before starting another run, since its output names are reused.

## Reproduce only in a budgeted session

The executable entry point is `bin/atlahs-quick-test.sh`; `--image` limits it to the image stage. Do not
launch it merely to inspect state. It can build large images, download roughly 11 GB of traces and run
for a long time. The checked-in caps are 8 GiB RAM, no container swap and four CPUs, and the prior full
quick test exceeded that memory cap. Blindly retrying at the same limit is not a remedy.

For a new attempt, first choose a supported smaller trace/case or arrange a measured larger resource
window, then record source revision, trace, topology, backend, parameters and outcome. Do not raise caps
against the adopted cluster's reserve or launch a second simulation alongside a running one. Keep its
process/log/verdict independent of your SSH session. There is no completed Kubernetes Job integration in
the tracked profile.

A full pass needs the script's final zero-failure result, both backend execution checks and no Docker OOM.
A short run, cached GOAL/bin file or CLI exit zero alone is insufficient. Retain logs and result files
for comparison; do not delete the shared vendor tree, caches or traces as routine cleanup.

[Build deviations and provenance](../../simulation/atlahs/README.md) · [Failed-run evidence](../evidence/claims-audit-atlahs-failure.txt) · [Project index](README.md)
