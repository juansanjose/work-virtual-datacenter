# ATLAHS: the pinned simulation toolchain

Phase 6 asks for `spcl/atlahs` to be pinned with its recursive submodules, its documented container build and
quick test reproduced with supplied traces, and the backends verified at that revision, before any lab
integration. This directory holds the pin and the reproduction; `bin/atlahs-quick-test.sh` is what runs it.

## The pin

| what | value |
|---|---|
| repository | `https://github.com/spcl/atlahs` (MIT) |
| revision | `fb51a99f908e550318056ebb3e084f3d2fff55bd` on `main`, committed 2026-05-12 |
| why a commit and not a tag | **the repository publishes no tags**, so a commit is the only honest pin |
| where it is cloned | `/srv/vdc/vendor/atlahs`, outside this repository: 796 MB before the image build |
| submodules | 18, each checked out at the revision the superproject records |

The submodule detail is worth stating because getting it wrong is silent. A clone with
`--recurse-submodules --shallow-submodules` fetches each submodule's **branch tip** (`apps/ai/vllm` came down
at `fd75a7a`, `heads/main`), not the commit the superproject records (`ba41cc90`). `git submodule status`
shows those as `+` lines. The pinned state is what `git submodule update --init --recursive --depth 1` gives,
and the reproduction script refuses to run if any submodule is off its recorded commit.

## The documented flow, which is what is reproduced

    docker build -t atlahs .                                     # the image, from the repo's own Dockerfile
    docker run --user $(id -u):$(id -g) -v $(pwd):/workspace atlahs build -r   # the components
    docker run --user $(id -u):$(id -g) -v $(pwd):/workspace atlahs run -q     # the quick test

The quick test fetches a small subset of the ATLAHS trace collection from the SPCL storage server, converts
raw traces of an AI application (NSight Systems reports) and an HPC application (PMPI traces) into GOAL, and
simulates the resulting workloads with **LogGOPSim** and **htsim**. That is exactly the "backend support at the
pinned revision" the plan asks to verify, so the quick test is the verification rather than a separate probe.

The backends are vendored in-tree rather than pulled: `sim/LogGOPSim` and `sim/htsim-backend`, with the
repository's own demo scripts driving them (`demo/ai_nccl/04_run_loggopsim.sh`,
`demo/ai_nccl/05_run_htsim.sh`, `demo/hpc/03_run_loggopsim.sh`, `demo/hpc/04_run_htsim.sh`).

## The base image, and the one thing that is not pinned by us

The Dockerfile's base is `nvcr.io/nvidia/pytorch:24.10-py3`, an NVIDIA NGC image. It pulls **without
credentials** from this host, which was verified before relying on it, and it is **22.9 GB** on its own: the
whole build runs to several tens of GB of layers, which is worth knowing before starting it on a host with other
work. It is a CUDA image even though the simulation backends are CPU-only, because the AI half of the toolchain
traces real training runs, which is the part the plan says to defer.

Upstream pins nothing here, so the image's own content is whatever NGC's `24.10-py3` tag resolves to on the
day it is pulled. The reproduction script records the image id it built, so a later run can tell whether the
tag moved under it.

## What this does NOT claim

- No cluster integration and no Kubernetes Job: the plan's item 5 asks for `simulation/atlahs/` with a
  Job manifest and trace storage, and that is the next step, not this one.
- Nothing here traces a real workload. The traces come from upstream's collection, which is where the plan
  says to start.
- No comparison between simulated and measured behaviour: the plan requires equivalent, supported scenarios
  before that comparison means anything.
