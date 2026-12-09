#!/bin/sh
# Fill the /data volume (a 32 MiB tmpfs, see docker.flags) until ENOSPC,
# the way a runaway log or backup job would.
mkdir -p /var/log
dd if=/dev/zero of=/data/backup-$(date +%F).tar bs=1M 2>/dev/null || true
echo "$(date -Is) app[42]: ERROR write /data/uploads/tmp123: no space left on device" >> /var/log/app.log
touch /tmp/onduty-ready
exec sleep infinity
