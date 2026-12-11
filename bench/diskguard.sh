# Sourced by bench/run.sh and bench/matrix.sh. The bench builds an image per
# scenario and distro and its containers write to the same disk as Docker,
# so a nearly full host disk makes disk-filling (and the scenarios) report
# the host, not the scenario. Stop before that happens.
#
#   FORCE=1 bench/run.sh   # run anyway

diskguard() {
  [ "${FORCE:-0}" = 1 ] && return 0
  local dir pct avail_kb
  dir="$(docker info -f '{{.DockerRootDir}}' 2>/dev/null)"
  [ -d "$dir" ] || dir=/
  read -r pct avail_kb < <(df -P -k "$dir" 2>/dev/null | awk 'NR == 2 { sub(/%/, "", $5); print $5, $4 }')
  [ -n "${pct:-}" ] || return 0
  if [ "$pct" -gt 80 ] || [ "$avail_kb" -lt $((8 * 1024 * 1024)) ]; then
    cat >&2 <<MSG
==> STOP: the disk Docker uses ($dir) is ${pct}% full with $((avail_kb / 1024 / 1024))G free.
    The bench needs it at most 80% full and at least 8G free: its images and
    containers write to that disk, and a filling host disk shows up in the
    scenarios as disk-filling or disk-full findings that are not theirs.
    Free space (bench images, build cache, old run output), then run again:

      docker images --format '{{.Repository}}:{{.Tag}}' | grep '^onduty-bench/' | xargs -r docker rmi
      docker builder prune -af
      rm -rf bench/out/run-*

    Or run anyway with FORCE=1.
MSG
    return 1
  fi
}
