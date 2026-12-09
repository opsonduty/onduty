#!/bin/sh
# A worker grows without bound inside a 64 MiB memory cgroup (see docker.flags)
# until the kernel OOM killer kills it. oom_score_adj=1000 makes the worker the
# certain victim, so the OOM killer never picks this script (PID 1) or a
# `docker exec` helper instead, which would kill the container or the probe.
sh -c 'echo 1000 > /proc/self/oom_score_adj; exec tail /dev/zero'
rc=$?
echo "$(date -Is) supervisor: worker exited with status $rc" >> /var/log/app.log
touch /tmp/onduty-ready
exec sleep infinity
