#!/usr/bin/env bash
# Tests bench/run.sh's skip file: a scenario listed for the run's distro is
# reported as SKIP with its reason, never built or run, and left out of the
# score; on any other distro it runs as usual. No container is started:
# the only scenario run on the other distro fails at docker build.
#
#   bench/test-skip.sh
set -u
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
T="$(mktemp -d)"
trap 'rm -rf "$T"' EXIT
mkdir -p "$T/scen/needs-cgroup-v1"
printf 'FROM scratch\nRUN false\n' >"$T/scen/needs-cgroup-v1/Dockerfile"
printf '# comment\nskipme:1 needs cgroup v1 on the host\n' >"$T/scen/needs-cgroup-v1/skip"

fail=0
out="$(DISTRO=skipme:1 SCEN_DIR="$T/scen" OUT="$T/out1" FORCE=1 "$ROOT/bench/run.sh" 2>&1)"; rc=$?
echo "$out" | grep -qx 'SKIP  needs-cgroup-v1  (needs cgroup v1 on the host)' || { echo "FAIL: no SKIP line with the reason"; fail=1; }
echo "$out" | grep -qx 'Score: 0/0 (1 skipped)' || { echo "FAIL: score should be 0/0 (1 skipped)"; fail=1; }
[ $rc = 0 ] || { echo "FAIL: a run with only skipped scenarios exits $rc"; fail=1; }
ls "$T/out1"/skipme-1/needs-cgroup-v1.build.log >/dev/null 2>&1 && { echo "FAIL: a skipped scenario was built"; fail=1; }

out="$(DISTRO=debian:12 SCEN_DIR="$T/scen" OUT="$T/out2" FORCE=1 "$ROOT/bench/run.sh" 2>&1)"
echo "$out" | grep -q '^FAIL  needs-cgroup-v1' || { echo "FAIL: on another distro the scenario must run"; fail=1; }
echo "$out" | grep -qx 'Score: 0/1' || { echo "FAIL: score should be 0/1"; fail=1; }

[ $fail = 0 ] && echo "PASS: bench/test-skip.sh"
exit $fail
