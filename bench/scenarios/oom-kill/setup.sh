#!/bin/sh
# A worker grows without bound inside a 64 MiB memory cgroup (see docker.flags)
# until the kernel OOM killer kills it. The container starts with
# oom_score_adj=-500 (docker.flags), which protects this script (PID 1) and
# `docker exec` probes; the worker raises itself to 1000 (no privilege needed)
# so it is always the victim, even in a second OOM while it is still dying.
sh -c 'echo 1000 > /proc/self/oom_score_adj; exec tail /dev/zero'
rc=$?
echo "$(date -Is) supervisor: worker exited with status $rc" >> /var/log/app.log
touch /tmp/onduty-ready
exec sleep infinity
