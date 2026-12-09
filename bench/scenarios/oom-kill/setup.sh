#!/bin/sh
# A worker grows without bound inside a 64 MiB memory cgroup (see docker.flags)
# until the kernel OOM killer kills it.
tail /dev/zero
rc=$?
echo "$(date -Is) supervisor: worker exited with status $rc" >> /var/log/app.log
touch /tmp/onduty-ready
exec sleep infinity
