#!/usr/bin/env bash
# Tests bench/diskguard.sh with a fake df: the bench stops on a host disk
# above 80% or with less than 8G free, says how to free space, and runs
# with FORCE=1.
#
#   bench/test-diskguard.sh
set -u
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
T="$(mktemp -d)"
trap 'rm -rf "$T"' EXIT
fail=0

# fakedf PCT AVAIL_KB: a df that reports this usage for any path.
fakedf() {
  printf '#!/bin/sh\necho "Filesystem 1024-blocks Used Available Capacity Mounted on"\necho "/dev/root 30000000 1 %s %s%% /"\n' "$2" "$1" >"$T/df"
  chmod +x "$T/df"
}
guard() { PATH="$T:$PATH" FORCE="${FORCE:-0}" bash -c ". '$ROOT/bench/diskguard.sh'; diskguard" 2>"$T/msg"; }
check() { # name expected-rc
  local rc; guard; rc=$?
  if [ "$rc" = "$2" ]; then echo "ok    $1"; else echo "FAIL  $1 (exit $rc, want $2)"; cat "$T/msg"; fail=1; fi
}

fakedf 47 15000000; check "47% full, 15G free: runs" 0
fakedf 81 15000000; check "81% full: stops" 1
grep -q "81% full" "$T/msg" && grep -q "docker builder prune -af" "$T/msg" && grep -q "FORCE=1" "$T/msg" \
  && echo "ok    the message names the usage, the cleanup command and FORCE=1" \
  || { echo "FAIL  message:"; cat "$T/msg"; fail=1; }
fakedf 60 7000000;  check "60% full but 6G free: stops" 1
fakedf 80 8388608;  check "exactly 80% and 8G free: runs" 0
FORCE=1 fakedf 95 1000000; FORCE=1 check "95% full with FORCE=1: runs" 0

# run.sh and matrix.sh stop before building anything (exit 3).
fakedf 95 1000000
PATH="$T:$PATH" "$ROOT/bench/run.sh" healthy >"$T/run.out" 2>&1; rc=$?
[ "$rc" = 3 ] && ! grep -q "building onduty" "$T/run.out" && echo "ok    run.sh stops before building (exit 3)" \
  || { echo "FAIL  run.sh exit $rc:"; cat "$T/run.out"; fail=1; }
PATH="$T:$PATH" "$ROOT/bench/matrix.sh" debian:12 >"$T/matrix.out" 2>&1; rc=$?
[ "$rc" = 3 ] && echo "ok    matrix.sh stops (exit 3)" || { echo "FAIL  matrix.sh exit $rc:"; cat "$T/matrix.out"; fail=1; }
exit $fail
