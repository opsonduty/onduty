#!/bin/sh
# A nightly update run hung while holding the package-manager lock and was
# left stopped (Ctrl-Z in a forgotten session). Every later run fails.
mkdir -p /var/log
if command -v apt-get >/dev/null; then
  flock -x /var/lib/dpkg/lock-frontend sleep infinity &
  HOLDER=$!
  sleep 1
  kill -STOP "$HOLDER"
  for _ in 1 2 3; do
    { echo "$(date -u '+%Y-%m-%d %H:%M:%S') nightly-update: apt-get -y upgrade"
      DEBIAN_FRONTEND=noninteractive apt-get -y -o DPkg::Lock::Timeout=0 install nano 2>&1; } >>/var/log/nightly-update.log
  done
else
  sleep infinity &
  HOLDER=$!
  kill -STOP "$HOLDER"
  echo "$HOLDER" >/var/lib/dnf/rpmdb_lock.pid
  for _ in 1 2; do
    { echo "$(date -u '+%Y-%m-%d %H:%M:%S') nightly-update: dnf -y upgrade"
      timeout 8 dnf -y -C install nano 2>&1; } >>/var/log/nightly-update.log
  done
fi
touch /tmp/onduty-ready
exec sleep infinity
