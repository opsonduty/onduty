#!/usr/bin/env bash
# Runs every broken-server scenario in bench/scenarios/ and prints a score.
#
#   bench/run.sh              # all scenarios
#   SCEN_DIR=bench/blind bench/run.sh # another scenario set (relative to the repo root or absolute)
#                             (bench/blind is scored with score -any: keywords vs any finding)
#   bench/run.sh disk-full    # only the named ones
#   KEEP=1 bench/run.sh ...   # keep containers and reports for debugging
#   DISTRO=almalinux:9 bench/run.sh   # base image (default debian:12)
#   AS_USER=nobody bench/run.sh       # run onduty as this user inside the container
#
# A scenario directory may hold docker.flags (extra docker run flags),
# docker.network (run on a user-defined network) and run.user (always run
# onduty as this user).
#
# Runs are parallel-safe: each has a RUN_ID (default: timestamp + PID) that
# prefixes its container names and gives it its own output directory,
# bench/out/run-<RUN_ID>/ (binaries, reports, logs); bench/out/latest points
# at the newest. Only this run's containers are removed on exit.
#
# Each scenario is a container that breaks itself (setup.sh) and then
# touches /tmp/onduty-ready. onduty is bind-mounted read-only and run with
# `diagnose --no-llm --format json`; bench/score compares the report with
# expected.yaml. Nothing here touches the host beyond docker build/run.
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DISTRO="${DISTRO:-debian:12}"
SCEN_DIR="${SCEN_DIR:-bench/scenarios}"
case "$SCEN_DIR" in /*) SCEN="$SCEN_DIR" ;; *) SCEN="$ROOT/$SCEN_DIR" ;; esac
[ -d "$SCEN" ] || { echo "SCEN_DIR $SCEN_DIR: no such directory"; exit 2; }
SET="$(basename "$SCEN")"
# The blind holdout set is scored by keywords against any finding: its
# expected finding ids were never seen while writing playbooks.
SCORE_FLAGS=()
[ "$SET" = blind ] && SCORE_FLAGS=(-any)
TAG="$(echo "$DISTRO" | tr ':/' '--')"
RUN_ID="${RUN_ID:-$(date +%Y%m%d-%H%M%S)-$$}"
OUT="${OUT:-$ROOT/bench/out/run-$RUN_ID}"
RUNOUT="$OUT/$TAG${AS_USER:+-$AS_USER}"
mkdir -p "$OUT" "$RUNOUT"
ln -sfn "$OUT" "$ROOT/bench/out/latest" 2>/dev/null || true
PREFIX="onduty-bench-$RUN_ID"
cleanup() {
  [ "${KEEP:-0}" = 1 ] && return
  docker ps -aq --filter "name=^$PREFIX-" | xargs -r docker rm -f >/dev/null 2>&1
  docker network rm "$PREFIX-net" >/dev/null 2>&1
}
trap cleanup EXIT
trap 'exit 130' INT TERM
echo "==> run $RUN_ID, scenarios $SCEN_DIR, distro $DISTRO${AS_USER:+, onduty runs as $AS_USER}, output $OUT"

echo "==> building onduty (static) and scorer"
( cd "$ROOT" && CGO_ENABLED=0 go build -trimpath -o "$OUT/onduty" ./cmd/onduty ) \
  || { echo "build failed: onduty cannot run, every scenario scores 0"; BUILD_FAILED=1; }
( cd "$ROOT" && go build -o "$OUT/score" ./bench/score ) || exit 2

if [ $# -gt 0 ]; then
  scenarios=("$@")
else
  scenarios=()
  for d in "$SCEN"/*/; do scenarios+=("$(basename "$d")"); done
fi

pass=0; total=0
results=()
for s in "${scenarios[@]}"; do
  dir="$SCEN/$s"
  total=$((total + 1))
  name="$PREFIX-$s-$TAG"
  img="onduty-bench/$SET-$s:$TAG"
  report="$RUNOUT/$s.json"
  rm -f "$report"

  printf '==> %-16s ' "$s"
  if [ "${BUILD_FAILED:-0}" = 1 ]; then
    results+=("FAIL  $s  (onduty did not build)"); echo FAIL; continue
  fi
  if ! docker build -q --build-arg "BASE=$DISTRO" -t "$img" "$dir" >"$RUNOUT/$s.build.log" 2>&1; then
    results+=("FAIL  $s  (docker build failed, see $RUNOUT/$s.build.log)"); echo FAIL; continue
  fi

  docker rm -f "$name" >/dev/null 2>&1
  # docker.network: run on a user-defined network (Docker's embedded DNS,
  # 127.0.0.11, exists only there). run.user: run onduty as this user
  # whatever AS_USER says (a scenario about non-root runs).
  netflag=()
  if [ -f "$dir/docker.network" ]; then
    docker network inspect "$PREFIX-net" >/dev/null 2>&1 || docker network create "$PREFIX-net" >/dev/null
    netflag=(--network "$PREFIX-net")
  fi
  runuser="$(cat "$dir/run.user" 2>/dev/null)"; runuser="${runuser:-${AS_USER:-}}"
  # shellcheck disable=SC2046
  if ! runerr=$(docker run -d --name "$name" "${netflag[@]}" \
    -v "$OUT/onduty:/usr/local/bin/onduty:ro" \
    $(cat "$dir/docker.flags" 2>/dev/null) \
    "$img" 2>&1 >/dev/null); then
    results+=("FAIL  $s  (docker run failed: $(echo "$runerr" | tail -1))"); echo FAIL; continue
  fi

  ready=0
  for _ in $(seq 1 60); do
    if docker exec "$name" test -f /tmp/onduty-ready 2>/dev/null; then ready=1; break; fi
    sleep 1
  done
  if [ $ready = 0 ]; then
    { docker inspect -f 'status={{.State.Status}} exit={{.State.ExitCode}} oomkilled={{.State.OOMKilled}}' "$name"
      docker logs --tail 50 "$name"; } >"$RUNOUT/$s.notready.log" 2>&1
    results+=("FAIL  $s  (scenario never became ready, see $RUNOUT/$s.notready.log)"); echo FAIL
    [ "${KEEP:-0}" = 1 ] || docker rm -f "$name" >/dev/null 2>&1
    continue
  fi

  docker exec ${runuser:+-u "$runuser"} "$name" onduty diagnose --no-llm --format json >"$report" 2>"$RUNOUT/$s.stderr"
  rc=$?
  if [ ! -s "$report" ]; then
    results+=("FAIL  $s  (onduty produced no report: exit $rc, report file $( [ -e "$report" ] && echo empty || echo missing ): $(head -c 300 "$RUNOUT/$s.stderr" 2>/dev/null | tr '\n' ' '))")
    echo FAIL
    [ "${KEEP:-0}" = 1 ] || docker rm -f "$name" >/dev/null 2>&1
    continue
  fi
  if verdict=$("$OUT/score" "${SCORE_FLAGS[@]}" "$dir/expected.yaml" "$report" 2>&1); then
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
