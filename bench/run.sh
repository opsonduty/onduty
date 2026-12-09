#!/usr/bin/env bash
# Runs every broken-server scenario in bench/scenarios/ and prints a score.
#
#   bench/run.sh              # all scenarios
#   bench/run.sh disk-full    # only the named ones
#   KEEP=1 bench/run.sh ...   # keep containers and reports for debugging
#
# Each scenario is a container that breaks itself (setup.sh) and then
# touches /tmp/onduty-ready. onduty is bind-mounted read-only and run with
# `diagnose --no-llm --format json`; bench/score compares the report with
# expected.yaml. Nothing here touches the host beyond docker build/run.
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT="${OUT:-$ROOT/bench/out}"
mkdir -p "$OUT"

echo "==> building onduty (static) and scorer"
( cd "$ROOT" && CGO_ENABLED=0 go build -trimpath -o "$OUT/onduty" ./cmd/onduty ) \
  || { echo "build failed: onduty cannot run, every scenario scores 0"; BUILD_FAILED=1; }
( cd "$ROOT" && go build -o "$OUT/score" ./bench/score ) || exit 2

if [ $# -gt 0 ]; then
  scenarios=("$@")
else
  scenarios=()
  for d in "$ROOT"/bench/scenarios/*/; do scenarios+=("$(basename "$d")"); done
fi

pass=0; total=0
results=()
for s in "${scenarios[@]}"; do
  dir="$ROOT/bench/scenarios/$s"
  total=$((total + 1))
  name="onduty-bench-$s"
  img="onduty-bench/$s"
  report="$OUT/$s.json"
  rm -f "$report"

  printf '==> %-16s ' "$s"
  if [ "${BUILD_FAILED:-0}" = 1 ]; then
    results+=("FAIL  $s  (onduty did not build)"); echo FAIL; continue
  fi
  if ! docker build -q -t "$img" "$dir" >"$OUT/$s.build.log" 2>&1; then
    results+=("FAIL  $s  (docker build failed, see $OUT/$s.build.log)"); echo FAIL; continue
  fi

  docker rm -f "$name" >/dev/null 2>&1
  # shellcheck disable=SC2046
  docker run -d --name "$name" \
    -v "$OUT/onduty:/usr/local/bin/onduty:ro" \
    $(cat "$dir/docker.flags" 2>/dev/null) \
    "$img" >/dev/null || { results+=("FAIL  $s  (docker run failed)"); echo FAIL; continue; }

  ready=0
  for _ in $(seq 1 60); do
    if docker exec "$name" test -f /tmp/onduty-ready 2>/dev/null; then ready=1; break; fi
    sleep 1
  done
  if [ $ready = 0 ]; then
    { docker inspect -f 'status={{.State.Status}} exit={{.State.ExitCode}} oomkilled={{.State.OOMKilled}}' "$name"
      docker logs --tail 50 "$name"; } >"$OUT/$s.notready.log" 2>&1
    results+=("FAIL  $s  (scenario never became ready, see $OUT/$s.notready.log)"); echo FAIL
    [ "${KEEP:-0}" = 1 ] || docker rm -f "$name" >/dev/null 2>&1
    continue
  fi

  docker exec "$name" onduty diagnose --no-llm --format json >"$report" 2>"$OUT/$s.stderr"
  if verdict=$("$OUT/score" "$dir/expected.yaml" "$report" 2>&1); then
    pass=$((pass + 1)); results+=("PASS  $s  $verdict"); echo PASS
  else
    results+=("FAIL  $s  $verdict"); echo FAIL
  fi
  [ "${KEEP:-0}" = 1 ] || docker rm -f "$name" >/dev/null 2>&1
done

echo
printf '%s\n' "${results[@]}"
echo
echo "Score: $pass/$total"
[ "$pass" = "$total" ]
