#!/usr/bin/env bash
# Records demo/onduty.gif: onduty diagnosing the nginx-crashed bench scenario.
# Needs Docker and vhs (https://github.com/charmbracelet/vhs).
#
#   demo/record.sh
#
# Builds onduty, starts the scenario container as "onduty-demo" (hostname
# web1, onduty bind-mounted read-only), renders demo/onduty.tape and removes
# the container. Nothing outside the container is broken.
#
# If vhs fails with "could not start browser" (Ubuntu 24.04+ restricts the
# unprivileged user namespaces Chromium's sandbox needs), run it as
# VHS_NO_SANDBOX=true demo/record.sh: the browser only renders vhs's local
# terminal page.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
command -v vhs >/dev/null || { echo "vhs not found: https://github.com/charmbracelet/vhs#installation" >&2; exit 1; }

SCEN=bench/scenarios/nginx-crashed
NAME=onduty-demo
make build >/dev/null
docker build -q --build-arg "BASE=${DISTRO:-debian:12}" -t onduty-demo/nginx-crashed "$SCEN" >/dev/null
docker rm -f "$NAME" >/dev/null 2>&1 || true
trap 'docker rm -f "$NAME" >/dev/null 2>&1 || true' EXIT
# shellcheck disable=SC2046
docker run -d --name "$NAME" --hostname web1 \
  -v "$ROOT/bin/onduty:/usr/local/bin/onduty:ro" \
  $(cat "$SCEN/docker.flags" 2>/dev/null) \
  onduty-demo/nginx-crashed >/dev/null

for _ in $(seq 1 60); do
  docker exec "$NAME" test -f /tmp/onduty-ready 2>/dev/null && break
  sleep 1
done
docker exec "$NAME" test -f /tmp/onduty-ready || { echo "scenario never became ready" >&2; exit 1; }

vhs demo/onduty.tape
echo "wrote demo/onduty.gif" >&2
