#!/usr/bin/env bash
# Tests bench/run.sh's setup retry: a scenario whose container dies before
# it is ready is started again (at most MAX_SETUP_RETRIES times) and the
# retry is logged; one that always dies still fails.
#
#   bench/test-setup-retry.sh
set -u
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
T="$(mktemp -d)"
trap 'rm -rf "$T"' EXIT
mkdir -p "$T/scen" "$T/state"
chmod 777 "$T/state"

# flaky: dies (exit 137) on its first two starts, then works. The attempt
# count lives in a host directory, since each start is a new container.
# always-dies: never gets ready.
for s in flaky always-dies; do
  d="$T/scen/$s"; mkdir -p "$d"
  printf 'ARG BASE=debian:12\nFROM ${BASE}\nCOPY setup.sh /setup.sh\nRUN chmod +x /setup.sh\nCMD ["/setup.sh"]\n' >"$d/Dockerfile"
  echo "-v $T/state:/state" >"$d/docker.flags"
  printf 'expect: []\nexact: true\n' >"$d/expected.yaml"
done
cat >"$T/scen/flaky/setup.sh" <<'S'
#!/bin/sh
n=$(cat /state/flaky 2>/dev/null || echo 0); echo $((n + 1)) >/state/flaky
[ "$n" -lt 2 ] && exit 137
touch /tmp/onduty-ready
exec sleep infinity
S
printf '#!/bin/sh\nexit 137\n' >"$T/scen/always-dies/setup.sh"

out="$(SCEN_DIR="$T/scen" RUN_ID="selftest-$$" OUT="$T/out" "$ROOT/bench/run.sh" 2>&1)"
fail=0
check() { if grep -qE -- "$1" <<<"$out"; then echo "ok    $2"; else echo "FAIL  $2"; fail=1; fi; }
check '^PASS  flaky .*\[setup retried 2x: container died before ready: exit 137' "flaky scenario passes after 2 logged retries"
check 'flaky: container died before it was ready \(exit 137, oomkilled=false\), attempt 1 of 3' "each retry is logged as it happens"
check '^FAIL  always-dies  \(scenario never became ready after 3 attempt\(s\)' "a scenario that always dies fails after 3 attempts"
[ "$(cat "$T/state/flaky")" = 3 ] && echo "ok    flaky was started exactly 3 times" || { echo "FAIL  flaky started $(cat "$T/state/flaky") times"; fail=1; }
[ $fail = 0 ] || { echo; echo "$out"; }
exit $fail
