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
| where it is cloned | `/srv/vdc/vendor/atlahs`, outside this repository: **12 GB** with all 17 submodules checked out, and another 11 GB once the quick test downloads its traces |
| submodules | 17 direct, 25 recursive entries, checked out at the recorded revisions |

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

## The adapted image

The upstream Dockerfile names `nvcr.io/nvidia/pytorch:24.10-py3`. `Dockerfile.lab` pins that
base by digest and pins chakra to v0.0.4 to resolve the Python-version build failure described
below. The source pin and these two deviations are explicit; the original Dockerfile is not
claimed to build unchanged. The base was measured at 22.9 GB and pulled without credentials.

Both runtime steps are capped at 8 GiB RAM, no container swap, and four CPUs. The quick-test
checks refuse wrong source revisions, uninitialized/conflicted/off-pin submodules, and component
build failures before running the simulation. Cached nonempty GOAL/binary files are allowed:
the check reports availability and backend execution, not fresh conversion based on file age.
Regression checks: `python3 tests/atlahs_checks.py`.

## How the first run went, in order, including what is slow

Recorded because the plan asks for the quick test to be reproduced and each of these is part of what
reproducing it costs:

1. **The pin holds.** `fb51a99` with all 17 submodules at their recorded commits, which the script checks
   before doing anything else.
2. **The base image is 22.9 GB** and pulls without credentials.
3. **Upstream's Dockerfile does not build**, for the reason in the header of `Dockerfile.lab`: chakra from a
   moving branch now needs Python >= 3.11 and the image has 3.10.12. With that one line pinned to chakra's
   only tag, the build completes. It is also **flaky over the network**: the pip layer logged 240
   `Name or service not known` retry warnings and recovered from every one, so a single failure there is not
   a verdict on the build.
4. **`atlahs build -r` completes**, building AstraSim and finding the schedgen binary.
5. **What the quick test costs**, measured rather than estimated: it downloads about **11 GB** of traces even in
   quick mode, against the more than 250 GB the repository warns the full reproduction needs. Its cases include
   `case_studies/llama_lgs_vs_htsim.bin` and `lulesh_packed.bin`, which are the repository's own LogGOPSim-versus-
   htsim comparisons, so the two backends are exercised against each other rather than one at a time.
6. **The quick test is not quick.** It converts an AI trace (Llama-7B on 128 GPUs) and an HPC trace to GOAL
   and simulates them with LogGOPSim and htsim. On this host the LogGOPSim case alone ran for more than ten
   minutes at 100% of one core, which is the simulator being a sequential flow-level model over a 128-rank
   workload rather than a hang. LogGOPSim was confirmed running with its parameters on the command line
   (`-L 3700 -o 200 -g 5 -G 0.04 -O 0 -S 0`) on the binary GOAL file it had just produced.

## The first attempt was interrupted, which is itself worth recording

The quick test was started from a session-backed process and that process was killed when the session ended, so
the run stopped with its output going nowhere: the pipeline log's last write is 29 hours before this was noticed,
the container had exited, and `bin/atlahs-quick-test.sh` never reached its verdict. What survived of the run
proves things that are real (LogGOPSim invoked twice, a 4.5 GB binarised workload produced from the 6.7 GB GOAL
file, the earlier steps reporting `[SUCCESS]`), but a run whose verdict was never printed is not a reproduced
quick test.

Two changes fix the cause rather than the symptom: the run now goes through `atlahs-quick-test-wrapper.sh` under
a process that survives the session, and the wrapper writes the exit status and every PASS/FAIL line to
`/srv/vdc/atlahs-quick-test.verdict` the moment the run ends, so losing the live output cannot lose the result.
The lesson generalises: a long run whose only record is a live pipe has no record.

## Outcome, 2026-11-06: the backends verified on a case that fits

The documented `run -q` cannot complete on this host, and the reason is now measured rather than suspected.
Its first AI case, Llama7B_N32_GPU128, converts to a 6.7 GB GOAL file and a 4.5 GB binary, and LogGOPSim needs
more than the 8 GiB bound for it: `Memory cgroup out of memory: Killed process 2405980 (LogGOPSim)
total-vm:9754344kB, anon-rss:8303840kB`. `run.py` asserts on that step and aborts, so the smaller cases that
would fit are never reached.

The plan asks to verify **backend support at the pinned revision**, and the repository ships a case study built
for exactly that: `llama_lgs_vs_htsim.bin`, simulated by both backends. `bin/atlahs-case-study.sh` runs the
repository's own three commands verbatim, at the same 8 GiB bound, and the result is **8 passed, 0 failed**:

| step | wall | result |
|---|---|---|
| htsim, 1 OS per leaf | 7m07s | 30,840,416 bytes, Total Number of NACKS 117764, Finished all |
| htsim, 4 OSes per leaf | 30m24s | 32,923,763 bytes, Total Number of NACKS 199996882, Finished all |
| LogGOPSim, same workload | 8s | 4 processes, 5,769,970 events, 721,246 ev/s, average FCT 27211.266636 |

No container OOM at the bound, peak RSS under 3 GB, host memory about 22 GiB available throughout, and the
adopted cluster untouched. The contrast is the point: the case study's workload is small in ranks and
simulates in eight seconds, while the quick test's first case exceeds the bound on its own.

`docs/evidence/vdc-atlahs.txt` has the full record, including that no case-study number is compared against
measured hardware and that the remaining cases were not run.

## What this does NOT claim

- No cluster integration and no Kubernetes Job: the plan's item 5 asks for `simulation/atlahs/` with a
  Job manifest and trace storage, and that is the next step, not this one.
- Nothing here traces a real workload. The traces come from upstream's collection, which is where the plan
  says to start.
- No comparison between simulated and measured behaviour: the plan requires equivalent, supported scenarios
  before that comparison means anything.

## Audit outcome, 2026-11-06

The bounded rerun was OOM-killed at 8 GiB, although upstream returned exit code zero.
Its executing shell script was also overwritten during this audit, producing a later parse error;
this is not a completed reproduction. The current script passes syntax checks and now verifies
Docker's OOM flag as well as exit status. The mock regression includes a zero-exit OOM case.
Do not modify the executing script during a long run; make changes in a separate checkout.
No new simulation was started. See `docs/evidence/claims-audit-atlahs-failure.txt`.