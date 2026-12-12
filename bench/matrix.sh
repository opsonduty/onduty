#!/usr/bin/env bash
# Runs the benchmark on several base distros and prints a scenario x distro table.
#
#   bench/matrix.sh                         # default distros
#   bench/matrix.sh ubuntu:24.04 debian:12  # chosen distros
#   EXTENDED=1 bench/matrix.sh              # older releases instead of the default 4:
#                                           # ubuntu:22.04 ubuntu:20.04 debian:11
#                                           # almalinux:8 rockylinux:8 centos:7
#                                           # (centos:7 is EOL: it builds from the
#                                           # prepared base in bench/bases/centos-7)
#   AS_USER=nobody bench/matrix.sh          # onduty as a non-root user
#   SCEN_DIR=bench/blind bench/matrix.sh    # another scenario set
#   FORCE=1 bench/matrix.sh                 # run even if the host disk is nearly full
#   KEEP_IMAGES=1 bench/matrix.sh           # keep each distro's scenario images
#   PRUNE_BUILD_CACHE=1 bench/matrix.sh     # also clear Docker's build cache after
#                                           # each distro (ALL of it, every project's)
#
# After each distro, its onduty-bench images (onduty-bench/*:<distro tag>)
# are removed: a full matrix keeps one distro's images on disk at a time,
# so it stays under the disk guard. An image another run still uses is left
# alone (docker rmi refuses it). Removing an image does not free its build
# cache (about 6.5G for all four distros): PRUNE_BUILD_CACHE=1 clears it
# with `docker builder prune -af`, which also clears other projects' cache on
# this Docker host, so it is off by default.
#
# Parallel-safe like run.sh: one RUN_ID and one output dir for all distros.
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck source=bench/diskguard.sh
. "$ROOT/bench/diskguard.sh"
diskguard || exit 3
RUN_ID="${RUN_ID:-$(date +%Y%m%d-%H%M%S)-$$}"
OUT="${OUT:-$ROOT/bench/out/run-$RUN_ID}"
mkdir -p "$OUT"
if [ $# -gt 0 ]; then distros=("$@")
elif [ "${EXTENDED:-0}" = 1 ]; then distros=(ubuntu:22.04 ubuntu:20.04 debian:11 almalinux:8 rockylinux:8 centos:7)
else distros=(ubuntu:24.04 debian:12 almalinux:9 rockylinux:9); fi

declare -A cell score
scen=()
for d in "${distros[@]}"; do
  log="$OUT/matrix-$(echo "$d" | tr ':/' '--')${AS_USER:+-$AS_USER}.log"
  DISTRO="$d" OUT="$OUT" RUN_ID="$RUN_ID" "$ROOT/bench/run.sh" >"$log" 2>&1
  if [ $? = 3 ]; then # the disk guard stopped it: the disk filled during the matrix
    cat "$log" >&2
    exit 3
  fi
  score[$d]="$(grep '^Score:' "$log" | sed 's/^Score: //')"
  while read -r verdict name rest; do
    cell["$name|$d"]="$verdict"
    [[ " ${scen[*]} " == *" $name "* ]] || scen+=("$name")
  done < <(grep -E '^(PASS|FAIL|SKIP)  ' "$log")
  echo "$d: ${score[$d]:-?}  (log: $log)" >&2
  if [ "${KEEP_IMAGES:-0}" != 1 ] && [ "${KEEP:-0}" != 1 ]; then
    tag="$(echo "$d" | tr ':/' '--')"
    docker images --format '{{.Repository}}:{{.Tag}}' --filter "reference=onduty-bench/*:$tag" \
      | xargs -r docker rmi >/dev/null 2>&1
  fi
  if [ "${PRUNE_BUILD_CACHE:-0}" = 1 ]; then
    docker builder prune -af >/dev/null 2>&1 || echo "$d: docker builder prune failed" >&2
  fi
done

printf '\n| scenario |'; for d in "${distros[@]}"; do printf ' %s |' "$d"; done
printf '\n|---|'; for _ in "${distros[@]}"; do printf -- '---|'; done; echo
for s in "${scen[@]}"; do
  printf '| %s |' "$s"
  for d in "${distros[@]}"; do
    case "${cell[$s|$d]:-}" in PASS) printf ' ✅ |';; FAIL) printf ' ❌ |';; SKIP) printf ' n/a |';; *) printf ' – |';; esac
  done; echo
done
printf '| **score** |'; for d in "${distros[@]}"; do printf ' **%s** |' "${score[$d]:-?}"; done; echo
