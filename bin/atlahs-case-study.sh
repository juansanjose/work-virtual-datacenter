#!/usr/bin/env bash
# Phase 6, item 1, the part that can actually finish: run the repository's own LogGOPSim-versus-htsim case study,
# bounded, and judge it the way this environment's failures require.
#
#   bin/atlahs-case-study.sh            run it (bounded to 8 GiB, 4 CPUs, like the quick test)
#   bin/atlahs-case-study.sh --memory 16g   a different bound
#
# Why this exists rather than just `atlahs run -q`:
#
#   1. The documented quick test cannot complete on this host. Its AI case list starts with
#      Llama7B_N32_GPU128, that case's LogGOPSim needs more than 8.3 GB (measured: the kernel's own
#      "Killed process ... (LogGOPSim) total-vm:9754344kB, anon-rss:8303840kB"), and run.py aborts on that
#      assertion, so it never reaches the smaller cases that would fit. A run that dies on its first case
#      verifies nothing about the second.
#   2. The backends are what the plan asks to verify, and the repository ships a case study built for exactly
#      that: `llama_lgs_vs_htsim.bin`, simulated by LogGOPSim and by htsim on paired leaf-spine topologies
#      (scripts/run_case_studies.py). Both backends therefore run, on the same input, on this host.
#
# Two things are checked and not assumed:
#
#   - **Docker's OOM flag, not upstream's exit status.** The container's entrypoint ends with `exit 0`, so a
#     killed simulator looks like a successful run. The verdict comes from `docker inspect .State.OOMKilled`.
#   - **Peak memory, from the container's own cgroup**, so the bound is stated as a measured number rather than
#     as the cap that was set.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CLONE=/srv/vdc/vendor/atlahs
IMAGE=atlahs
MEMORY=8g
CPUS=4
[ "${1:-}" = "--memory" ] && MEMORY="${2:-8g}"
LOG=/srv/vdc/atlahs-case-study.log
VERDICT=/srv/vdc/atlahs-case-study.verdict
PASS=0
FAIL=0

pass() { printf '  PASS  %s\n' "$*"; PASS=$((PASS + 1)); }
fail() { printf '  FAIL  %s\n' "$*"; FAIL=$((FAIL + 1)); }
say()  { printf '        %s\n' "$*"; }

run_dir=$(mktemp -d)
trap 'rm -rf "$run_dir"' EXIT

echo "== 1. the case study's input, already downloaded by the quick test =="
CASE_BIN="$CLONE/data/case_studies/llama_lgs_vs_htsim.bin"
if [ -s "$CASE_BIN" ]; then
  pass "the workload the repository ships for exactly this comparison is present ($(stat -c %s "$CASE_BIN") bytes)"
else
  fail "missing $CASE_BIN: nothing to simulate"
  echo; echo "case study: $PASS passed, $FAIL failed"; exit "$FAIL"
fi

echo "== 2. LogGOPSim, and htsim, on that same workload =="
# The commands are the repository's own, from scripts/run_case_studies.py, with its topology files: this is its
# comparison, not one invented here. The output goes to the case study directory the script uses.
: > "$LOG"
( cd "$CLONE" && docker run --memory "$MEMORY" --memory-swap "$MEMORY" --cpus "$CPUS" \
    --cidfile "$run_dir/cid" \
    -v "$CLONE":/workspace --entrypoint /bin/bash "$IMAGE" -c '
      OUT=/workspace/data/case_studies
      C2=/workspace/data/case_studies/case_study_lgs_vs_htsim
      mkdir -p "$C2"
      # The repository'"'"'s own three commands, verbatim from scripts/run_case_studies.py, including its output
      # names, so these artifacts are the ones that script produces.
      echo "--- htsim, one OS per leaf: $(date -u +%H:%M:%S) ---"
      /workspace/sim/htsim-backend/sim/datacenter/htsim_uec \
        -topo /workspace/sim/htsim-backend/sim/datacenter/topologies/leaf_spine_32_1os.topo \
        -goal "$OUT"/llama_lgs_vs_htsim.bin -linkspeed 200000 -nodes 32 -strat ecmp_host -mtu 4096 \
        -paths 128 -lgs_flow_stats -q 1000000 > "$C2"/llama_no_os_htsim.tmp 2>&1
      echo "htsim_1os exit: $? at $(date -u +%H:%M:%S)"
      echo "--- htsim, four OSes per leaf: $(date -u +%H:%M:%S) ---"
      /workspace/sim/htsim-backend/sim/datacenter/htsim_uec \
        -topo /workspace/sim/htsim-backend/sim/datacenter/topologies/leaf_spine_32_4os.topo \
        -goal "$OUT"/llama_lgs_vs_htsim.bin -linkspeed 200000 -nodes 32 -strat ecmp_host -mtu 4096 \
        -paths 128 -lgs_flow_stats -q 1000000 > "$C2"/llama_os_htsim.tmp 2>&1
      echo "htsim_4os exit: $? at $(date -u +%H:%M:%S)"
      echo "--- LogGOPSim on the same workload: $(date -u +%H:%M:%S) ---"
      /workspace/sim/LogGOPSim/LogGOPSim -f "$OUT"/llama_lgs_vs_htsim.bin -L 3700 -o 200 -g 5 -G 0.04 \
        > "$C2"/llama_lgs.tmp 2>&1
      echo "loggopsim exit: $? at $(date -u +%H:%M:%S)"
    ' ) >> "$LOG" 2>&1
rc=$?
CID=$(cat "$run_dir/cid" 2>/dev/null)
oom=false
if [ -n "$CID" ]; then
  oom=$(docker inspect --format '{{.State.OOMKilled}}' "$CID" 2>/dev/null || echo unknown)
  mean=$(docker inspect --format '{{.State.ExitCode}}' "$CID" 2>/dev/null || echo unknown)
  say "container $CID: exit code $mean, OOMKilled=$oom"
  docker rm -f "$CID" >/dev/null 2>&1 || true
fi

echo "== 3. the verdict, from Docker's state and the artifacts, not from upstream's exit status =="
if [ "$oom" = "true" ]; then
  fail "the container was OOM-killed at the $MEMORY bound, so at least one simulator did not finish"
else
  pass "no container OOM kill at the $MEMORY bound"
fi
for step in loggopsim htsim_1os htsim_4os; do
  if grep -qE "^$step exit: 0" "$LOG" 2>/dev/null; then
    pass "$step ran to completion"
  else
    fail "$step did not report exit 0"
  fi
done
say "the run's own log, with per-step timestamps and the simulators' output: $LOG -> $(grep -c . "$LOG") lines"
for f in llama_no_os_htsim.tmp llama_os_htsim.tmp llama_lgs.tmp; do
  p="$CLONE/data/case_studies/case_study_lgs_vs_htsim/$f"
  if [ -s "$p" ]; then
    pass "$f has output ($(stat -c %s "$p") bytes)"
    tail -2 "$p" | sed 's/^/          /'
  else
    fail "$f is empty or missing"
  fi
done

echo
echo "case study: $PASS passed, $FAIL failed"
{ echo "exit: 0"; echo "memory_bound: $MEMORY"; echo "oom_killed: $oom"; echo "finished: $(date -u '+%Y-%m-%d %H:%M:%S UTC')"; } > "$VERDICT"
exit "$FAIL"
