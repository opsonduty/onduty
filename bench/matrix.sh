#!/usr/bin/env bash
# Runs the benchmark on several base distros and prints a scenario x distro table.
#
#   bench/matrix.sh                         # default distros
#   bench/matrix.sh ubuntu:24.04 debian:12  # chosen distros
#   AS_USER=nobody bench/matrix.sh          # onduty as a non-root user
#   SCEN_DIR=bench/blind bench/matrix.sh    # another scenario set
#   FORCE=1 bench/matrix.sh                 # run even if the host disk is nearly full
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
if [ $# -gt 0 ]; then distros=("$@"); else distros=(ubuntu:24.04 debian:12 almalinux:9 rockylinux:9); fi

declare -A cell score
scen=()
for d in "${distros[@]}"; do
  log="$OUT/matrix-$(echo "$d" | tr ':/' '--')${AS_USER:+-$AS_USER}.log"
  DISTRO="$d" OUT="$OUT" RUN_ID="$RUN_ID" "$ROOT/bench/run.sh" >"$log" 2>&1
  if [ $? = 3 ]; then # the disk guard stopped it: the disk filled during the matrix
    cat "$log" >&2
    exit 3
  fi
  score[$d]="$(grep '^Score:' "$log" | awk '{print $2}')"
  while read -r verdict name rest; do
    cell["$name|$d"]="$verdict"
    [[ " ${scen[*]} " == *" $name "* ]] || scen+=("$name")
  done < <(grep -E '^(PASS|FAIL)  ' "$log")
  echo "$d: ${score[$d]:-?}  (log: $log)" >&2
done

printf '\n| scenario |'; for d in "${distros[@]}"; do printf ' %s |' "$d"; done
printf '\n|---|'; for _ in "${distros[@]}"; do printf -- '---|'; done; echo
for s in "${scen[@]}"; do
  printf '| %s |' "$s"
  for d in "${distros[@]}"; do
    case "${cell[$s|$d]:-}" in PASS) printf ' ✅ |';; FAIL) printf ' ❌ |';; *) printf ' – |';; esac
  done; echo
done
printf '| **score** |'; for d in "${distros[@]}"; do printf ' **%s** |' "${score[$d]:-?}"; done; echo
