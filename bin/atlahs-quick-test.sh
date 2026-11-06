#!/usr/bin/env bash
# Phase 6, item 1: reproduce ATLAHS's documented container build and quick test at a pinned revision.
#
#   bin/atlahs-quick-test.sh            build the components if needed, then run the quick test
#   bin/atlahs-quick-test.sh --image    only build the container image (long: the base is an NGC image)
#
# The plan asks for the pin, the documented build, the quick test with supplied traces, and verification that
# the backends exist at that revision. The quick test is that verification: it converts upstream traces to
# GOAL and simulates them with LogGOPSim and htsim, so a passing quick test is backend support demonstrated
# rather than asserted.
#
# Two things this script refuses to paper over:
#
#   - the revision. spcl/atlahs publishes no tags, so it is pinned by commit. If the clone is not at that
#     commit the script stops, because a quick test from a different revision proves nothing about this one.
#   - the submodules. A clone with --shallow-submodules lands on each submodule's branch tip instead of the
#     recorded commit, and `git submodule status` marks those with a leading `+`. That state renders, so it is
#     checked rather than assumed: it changes which version of vllm, astra-sim or lammps is in play.
set -uo pipefail

# Bound both build and simulation containers; see docs/vm102-recovery.md.

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ATLAHS_PIN=fb51a99f908e550318056ebb3e084f3d2fff55bd
CLONE=/srv/vdc/vendor/atlahs
IMAGE=atlahs
# The lab's own Dockerfile rather than the vendored one, because upstream's does not build (see the header of
# simulation/atlahs/Dockerfile.lab): it installs chakra from a moving branch whose current version needs
# Python >= 3.11 while the image's interpreter is 3.10.12. The lab file is upstream's with that one line
# pinned to a tag plus the base image pinned by digest, and the script prints the diff so the deviation is
# visible rather than buried.
DOCKERFILE="$REPO/simulation/atlahs/Dockerfile.lab"
PASS=0
FAIL=0

pass() { printf '  PASS  %s\n' "$*"; PASS=$((PASS + 1)); }
fail() { printf '  FAIL  %s\n' "$*"; FAIL=$((FAIL + 1)); }
say()  { printf '        %s\n' "$*"; }

echo "== 1. the clone is at the pinned revision, with the recorded submodules =="
if [ ! -d "$CLONE/.git" ]; then
  fail "$CLONE is not a clone; run: git clone --recurse-submodules https://github.com/spcl/atlahs.git $CLONE"
  echo; echo "atlahs: $PASS passed, $FAIL failed"; exit "$FAIL"
fi
head=$(git -C "$CLONE" rev-parse HEAD)
if [ "$head" = "$ATLAHS_PIN" ]; then
  pass "atlahs is at the pinned commit ${ATLAHS_PIN:0:12}"
else
  fail "atlahs is at ${head:0:12}, not the pinned ${ATLAHS_PIN:0:12}: this run would not be about the pinned revision"
fi
submodules=$(git -C "$CLONE" submodule status --recursive) || exit 1
off=$(printf '%s\n' "$submodules" | grep -cE '^[+U-]')
if [ "${off:-0}" -eq 0 ]; then
  pass "all submodules are at the revisions the superproject records"
else
  fail "$off submodule(s) are uninitialized, conflicted or off their recorded commits"
  printf '%s\n' "$submodules" | grep -E '^[+U-]' | head -5 | sed 's/^/          /'
fi
say "submodules: $(git -C "$CLONE" submodule status 2>/dev/null | wc -l) recorded"

[ "$FAIL" -eq 0 ] || exit 1

echo "== 2. the container image, from the repository's own Dockerfile =="
img=$(docker image inspect "$IMAGE" --format '{{.Id}}' 2>/dev/null)
if [ -n "$img" ]; then
  pass "image $IMAGE is present (${img:0:19})"
elif [ "${1:-}" = "--image" ] || ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  say "base image: $(grep -m1 '^FROM' "$DOCKERFILE" | awk '{print $2}')"
  say "the Dockerfile is $DOCKERFILE; its difference from upstream's is:"
  diff -u "$CLONE/Dockerfile" "$DOCKERFILE" | grep -E '^[+-][^+-]' | sed 's/^/          /' | head -6
  say "building; this takes a long time and several tens of GB of layers"
  if ( cd "$CLONE" && docker build -t "$IMAGE" -f "$DOCKERFILE" . ) > /srv/vdc/atlahs-docker-build.log 2>&1; then
    img=$(docker image inspect "$IMAGE" --format '{{.Id}}' 2>/dev/null)
    pass "image built (${img:0:19}); the build log is /srv/vdc/atlahs-docker-build.log"
  else
    fail "the image build failed; the last lines are in /srv/vdc/atlahs-docker-build.log"
    tail -8 /srv/vdc/atlahs-docker-build.log | sed 's/^/          /'
    echo; echo "atlahs: $PASS passed, $FAIL failed"; exit "$FAIL"
  fi
fi
[ "${1:-}" = "--image" ] && { echo; echo "atlahs image: $PASS passed, $FAIL failed"; exit "$FAIL"; }

echo "== 3. the components the documented flow builds =="
# `build -r` compiles what is needed to reproduce the paper's results. The container is run as the calling
# user and the repository is mounted at /workspace, exactly as the README documents.
if ( cd "$CLONE" && docker run --memory 8g --memory-swap 8g --cpus 4 --user "$(id -u):$(id -g)" -v "$PWD":/workspace "$IMAGE" build -r ) \
     > /srv/vdc/atlahs-build-components.log 2>&1; then
  pass "atlahs build -r completed"
else
  fail "atlahs build -r failed; last lines:"
  tail -10 /srv/vdc/atlahs-build-components.log | sed 's/^/          /'
fi

[ "$FAIL" -eq 0 ] || exit 1

echo "== 4. the quick test: upstream traces, converted to GOAL, simulated =="
run_dir=$(mktemp -d)
trap 'rm -rf "$run_dir"' EXIT
if ( cd "$CLONE" && docker run --memory 8g --memory-swap 8g --cpus 4 --user "$(id -u):$(id -g)" -v "$PWD":/workspace  --cidfile "$run_dir/cid" "$IMAGE" run -q ) \
     > /srv/vdc/atlahs-quick-test.log 2>&1; then
  # Upstream can exit zero after a simulator is OOM-killed. Docker's state is authoritative.
  if [ -s "$run_dir/cid" ] && [ "$(docker inspect --format '{{.State.OOMKilled}}' "$(cat "$run_dir/cid")")" = false ]; then
    pass "atlahs run -q exited zero without a container OOM kill"
  else
    fail "quick test was OOM-killed or its container state could not be verified"
  fi
else
  fail "atlahs run -q failed; last lines:"
  tail -12 /srv/vdc/atlahs-quick-test.log | sed 's/^/          /'
fi

echo "== 5. what the quick test exercised =="
# Asserted from its own output and artifacts, because a zero exit status from a pipeline like this can mean
# "nothing to do" as easily as "everything worked".
# Asserted on the binary being *executed*, not on the string appearing: "htsim" appears in the log from the
# very first download (case_studies/llama_lgs_vs_htsim.bin), so a name-match would pass while the backend had
# never run. That is exactly the kind of check that cannot fail, and the first version of this script had it.
# The htsim pattern is deliberately a path prefix rather than one binary name: that tree's Makefile builds many
# targets (htsim, htsim_dumbell_roce, htsim_dumbell_hpcc, htsim_mpswift ...) and which one the pipeline uses is
# upstream's business, so matching "/sim/htsim" accepts any of them without accepting a file name.
for spec in "LogGOPSim:/sim/LogGOPSim/LogGOPSim" "htsim:/sim/htsim"; do
  name="${spec%%:*}"; exe="${spec#*:}"
  ran=$(grep -E "Running command:.*${exe}" /srv/vdc/atlahs-quick-test.log 2>/dev/null | wc -l)
  if [ "${ran:-0}" -ge 1 ]; then
    pass "$name was executed ($ran invocation(s) of its binary at the pinned revision)"
  else
    fail "$name was never executed in this run: its binary is present but nothing ran it"
  fi
done
say "raw traces to GOAL to binary is the conversion chain; the binarised form is what the simulators read"
# Upstream reuses existing conversions. Age is not evidence of conversion or correctness.
# Require nonempty artifacts and executed backends; do not claim a fresh conversion on a cached run.
bins=$(find "$CLONE/data" -type f -name '*.bin' -size +0c 2>/dev/null | wc -l)
[ "${bins:-0}" -ge 1 ] && pass "$bins nonempty binary workload(s) available (may be cached)" || fail "no binary workloads available"
goals=$(find "$CLONE/data" -type f -name '*.goal' -size +0c 2>/dev/null | wc -l)
[ "${goals:-0}" -ge 1 ] && pass "$goals nonempty GOAL workload(s) available (may be cached)" || fail "no GOAL workloads available"
for f in "$CLONE/sim/LogGOPSim" "$CLONE/sim/htsim-backend"; do
  [ -e "$f" ] && pass "the backend is vendored in-tree: ${f#"$CLONE"/}" || fail "missing: ${f#"$CLONE"/}"
done
say "trace source, per the README: the ATLAHS trace collection at http://storage2.spcl.ethz.ch/traces/"
say "the run's own log: /srv/vdc/atlahs-quick-test.log"

echo
echo "atlahs: $PASS passed, $FAIL failed"
exit "$FAIL"
