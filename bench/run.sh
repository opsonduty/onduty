#!/usr/bin/env bash
# Runs every broken-server scenario in bench/scenarios/ and prints a score.
#
#   bench/run.sh              # all scenarios
#   SCEN_DIR=bench/blind bench/run.sh # another scenario set (relative to the repo root or absolute)
#                             (blind holdout sets, bench/blind*, are scored with score -any: keywords vs any finding)
#   bench/run.sh disk-full    # only the named ones
#   KEEP=1 bench/run.sh ...   # keep containers and reports for debugging
#   DISTRO=almalinux:9 bench/run.sh   # base image (default debian:12)
#   ARCH=arm64 bench/run.sh           # build onduty for this GOARCH and run the
#                                     # scenarios as --platform linux/<ARCH>
#                                     # (default: the host's; a foreign arch needs
#                                     # qemu binfmt: docker run --privileged --rm
#                                     # tonistiigi/binfmt --install arm64)
#   AS_USER=nobody bench/run.sh       # run onduty as this user inside the container
#   MAX_SETUP_RETRIES=0 bench/run.sh  # no restart of a scenario whose container dies
#                                     # before it is ready (default 2; retries are logged)
#   FORCE=1 bench/run.sh              # run even if the host disk is nearly full
#                                     # (default: stop above 80% or below 8G free)
#
# A scenario directory may hold docker.flags (extra docker run flags),
# docker.network (run on a user-defined network), run.user (always run
# onduty as this user) and skip (lines "<distro> <reason>": on that distro
# the scenario cannot be reproduced at all, so it is reported as SKIP with
# the reason and left out of the score).
#
# Runs are parallel-safe: each has a RUN_ID (default: timestamp + PID) that
# prefixes its container names and gives it its own output directory,
# bench/out/run-<RUN_ID>/ (binaries, reports, logs); bench/out/latest points
# at the newest. Only this run's containers are removed on exit.
#
# Each scenario is a container that breaks itself (setup.sh) and then
# prints a line ONDUTY-READY to stdout. The harness watches `docker logs`
# for it and never runs anything inside the container before that: a
# `docker exec` probe is a process in the scenario's cgroup, and in a
# memory-limited scenario it can be what tips the container over. (A
# setup.sh without the line, such as an older one that only touches
# /tmp/onduty-ready, is still probed for that file with docker exec.)
# onduty is bind-mounted read-only and run with
# `diagnose --no-llm --format json`; bench/score compares the report with
# expected.yaml. Nothing here touches the host beyond docker build/run.
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck source=bench/diskguard.sh
. "$ROOT/bench/diskguard.sh"
diskguard || exit 3
DISTRO="${DISTRO:-debian:12}"
SCEN_DIR="${SCEN_DIR:-bench/scenarios}"
MAX_SETUP_RETRIES="${MAX_SETUP_RETRIES:-2}"
case "$SCEN_DIR" in /*) SCEN="$SCEN_DIR" ;; *) SCEN="$ROOT/$SCEN_DIR" ;; esac
[ -d "$SCEN" ] || { echo "SCEN_DIR $SCEN_DIR: no such directory"; exit 2; }
SET="$(basename "$SCEN")"
# The blind holdout set is scored by keywords against any finding: its
# expected finding ids were never seen while writing playbooks.
SCORE_FLAGS=()
case "$SET" in blind*) SCORE_FLAGS=(-any) ;; esac
TAG="$(echo "$DISTRO" | tr ':/' '--')"
ARCH="${ARCH:-}"
PLATFORM=()
if [ -n "$ARCH" ]; then
  PLATFORM=(--platform "linux/$ARCH")
  # Image tags and output dirs carry the arch, so an arm64 run never reuses
  # (or overwrites) the host-arch images of the same distro.
  TAG="$TAG-$ARCH"
fi
RUN_ID="${RUN_ID:-$(date +%Y%m%d-%H%M%S)-$$}"
OUT="${OUT:-$ROOT/bench/out/run-$RUN_ID}"
# docker -v needs an absolute host path: a relative OUT is taken from the
# current directory.
case "$OUT" in /*) ;; *) OUT="$PWD/$OUT" ;; esac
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
echo "==> run $RUN_ID, scenarios $SCEN_DIR, distro $DISTRO${ARCH:+ ($ARCH)}${AS_USER:+, onduty runs as $AS_USER}, output $OUT"

# A distro whose stock image cannot install packages any more (CentOS 7:
# EOL, mirrors gone) has a prepared base in bench/bases/<distro tag>/,
# built here and used as BASE in place of the stock image.
BASE="$DISTRO"
basedir="$ROOT/bench/bases/$(echo "$DISTRO" | tr ':/' '--')"
if [ -f "$basedir/Dockerfile" ]; then
  BASE="onduty-bench/base:$TAG"
  echo "==> building prepared base $BASE from ${basedir#"$ROOT"/}"
  docker build -q "${PLATFORM[@]}" -t "$BASE" "$basedir" >"$RUNOUT/base.build.log" 2>&1 \
    || { echo "prepared base failed to build, see $RUNOUT/base.build.log"; exit 2; }
fi

echo "==> building onduty (static) and scorer"
( cd "$ROOT" && CGO_ENABLED=0 GOARCH="${ARCH:-$(go env GOARCH)}" go build -trimpath -o "$OUT/onduty" ./cmd/onduty ) \
  || { echo "build failed: onduty cannot run, every scenario scores 0"; BUILD_FAILED=1; }
( cd "$ROOT" && go build -o "$OUT/score" ./bench/score ) || exit 2

if [ $# -gt 0 ]; then
  scenarios=("$@")
else
  scenarios=()
  for d in "$SCEN"/*/; do scenarios+=("$(basename "$d")"); done
fi

pass=0; total=0; skipped=0
results=()
for s in "${scenarios[@]}"; do
  dir="$SCEN/$s"
  reason="$(awk -v d="$DISTRO" '$1 == d { $1 = ""; sub(/^ /, ""); print; exit }' "$dir/skip" 2>/dev/null)"
  if [ -n "$reason" ]; then
    skipped=$((skipped + 1)); results+=("SKIP  $s  ($reason)"); printf '==> %-16s SKIP\n' "$s"
    continue
  fi
  total=$((total + 1))
  name="$PREFIX-$s-$TAG"
  img="onduty-bench/$SET-$s:$TAG"
  report="$RUNOUT/$s.json"
  rm -f "$report"

  printf '==> %-16s ' "$s"
  if [ "${BUILD_FAILED:-0}" = 1 ]; then
    results+=("FAIL  $s  (onduty did not build)"); echo FAIL; continue
  fi
  if ! docker build -q "${PLATFORM[@]}" --build-arg "BASE=$BASE" -t "$img" "$dir" >"$RUNOUT/$s.build.log" 2>&1; then
    results+=("FAIL  $s  (docker build failed, see $RUNOUT/$s.build.log)"); echo FAIL; continue
  fi

  # docker.network: run on a user-defined network (Docker's embedded DNS,
  # 127.0.0.11, exists only there). run.user: run onduty as this user
  # whatever AS_USER says (a scenario about non-root runs).
  netflag=()
  if [ -f "$dir/docker.network" ]; then
    docker network inspect "$PREFIX-net" >/dev/null 2>&1 || docker network create "$PREFIX-net" >/dev/null
    netflag=(--network "$PREFIX-net")
  fi
  runuser="$(cat "$dir/run.user" 2>/dev/null)"; runuser="${runuser:-${AS_USER:-}}"

  # Start the scenario and wait for setup.sh to say it is ready. A container
  # that dies first (the OOM scenarios' own memory hog can take the whole
  # container down: exit 137) is a harness flake, not a detection miss: it
  # is started again, at most MAX_SETUP_RETRIES times, and the retry is
  # logged (in the result line and $s.notready.<attempt>.log).
  legacy=1
  grep -q 'ONDUTY-READY' "$dir/setup.sh" 2>/dev/null && legacy=0
  ready=0 died=0 retried=() runfail=""
  for attempt in $(seq 1 $((MAX_SETUP_RETRIES + 1))); do
    docker rm -f "$name" >/dev/null 2>&1
    # shellcheck disable=SC2046
    if ! runerr=$(docker run -d --name "$name" "${PLATFORM[@]}" "${netflag[@]}" \
      -v "$OUT/onduty:/usr/local/bin/onduty:ro" \
      $(cat "$dir/docker.flags" 2>/dev/null) \
      "$img" 2>&1 >/dev/null); then
      runfail="$(echo "$runerr" | tail -1)"; break
    fi
    died=0
    for _ in $(seq 1 60); do
      if [ "$legacy" = 1 ]; then
        docker exec "$name" test -f /tmp/onduty-ready 2>/dev/null && { ready=1; break; }
      elif docker logs "$name" 2>/dev/null | grep -qx 'ONDUTY-READY'; then
        ready=1; break
      fi
      if [ "$(docker inspect -f '{{.State.Running}}' "$name" 2>/dev/null)" != true ]; then died=1; break; fi
      sleep 1
    done
    [ $ready = 1 ] && break
    { docker inspect -f 'status={{.State.Status}} exit={{.State.ExitCode}} oomkilled={{.State.OOMKilled}}' "$name"
      docker logs --tail 50 "$name"; } >"$RUNOUT/$s.notready.$attempt.log" 2>&1
    [ $died = 1 ] || break # alive but never ready: a broken scenario, not a flake
    retried+=("$(docker inspect -f 'exit {{.State.ExitCode}}, oomkilled={{.State.OOMKilled}}' "$name" 2>/dev/null)")
    echo "    $s: container died before it was ready (${retried[-1]}), attempt $attempt of $((MAX_SETUP_RETRIES + 1))" >&2
  done
  if [ -n "$runfail" ]; then
    results+=("FAIL  $s  (docker run failed: $runfail)"); echo FAIL; continue
  fi
  if [ $ready = 0 ]; then
    results+=("FAIL  $s  (scenario never became ready after $attempt attempt(s), see $RUNOUT/$s.notready.$attempt.log)"); echo FAIL
    [ "${KEEP:-0}" = 1 ] || docker rm -f "$name" >/dev/null 2>&1
    continue
  fi
  note=""
  [ ${#retried[@]} -gt 0 ] && note="  [setup retried ${#retried[@]}x: container died before ready: ${retried[*]}]"

  docker exec ${runuser:+-u "$runuser"} "$name" onduty diagnose --no-llm --format json >"$report" 2>"$RUNOUT/$s.stderr"
  rc=$?
  if [ ! -s "$report" ]; then
    results+=("FAIL  $s  (onduty produced no report: exit $rc, report file $( [ -e "$report" ] && echo empty || echo missing ): $(head -c 300 "$RUNOUT/$s.stderr" 2>/dev/null | tr '\n' ' '))")
    echo FAIL
    [ "${KEEP:-0}" = 1 ] || docker rm -f "$name" >/dev/null 2>&1
    continue
  fi
  if verdict=$("$OUT/score" "${SCORE_FLAGS[@]}" "$dir/expected.yaml" "$report" 2>&1); then
    pass=$((pass + 1)); results+=("PASS  $s  $verdict$note"); echo PASS
  else
    # A finding on a healthy scenario is a false positive, often a flaky
    # one: keep the full report and the raw facts, taken right after it,
    # to see what the collectors saw.
    case "$s" in
      healthy*|*-healthy-*)
        cp "$report" "$RUNOUT/$s.fp-report.json"
        docker exec ${runuser:+-u "$runuser"} "$name" onduty facts >"$RUNOUT/$s.fp-facts.json" 2>>"$RUNOUT/$s.stderr"
        note="$note  [saved $RUNOUT/$s.fp-report.json and $s.fp-facts.json]" ;;
    esac
    results+=("FAIL  $s  $verdict$note"); echo FAIL
  fi
  [ "${KEEP:-0}" = 1 ] || docker rm -f "$name" >/dev/null 2>&1
done

echo
printf '%s\n' "${results[@]}"
echo
skipnote=""; [ "$skipped" -gt 0 ] && skipnote=" ($skipped skipped)"
echo "Score: $pass/$total$skipnote"
[ "$pass" = "$total" ]
