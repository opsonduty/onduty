#!/bin/sh
# Normal memory use: a busy box inside a 64 MiB limit, well under it.
# - an app worker that keeps 24 MiB of its own memory and touches it often
# - a reader that re-reads an 8 MiB data file every second (it stays cached)
# - earlier, a one-off read of a 96 MiB log much larger than the limit (the
#   nightly logrotate gzip): it left refault and major-fault counters high
#   and PSI averages up, but that is history, not pressure now.
# Report nothing.
mkdir -p /var/lib/app /var/log/app /usr/local/lib /usr/local/bin
for i in $(seq 0 11); do
  yes "$(date -Is) app[311]: GET /api/orders 200 12ms upstream=10.0.0.5:8080" | head -c 8388608 >> /var/log/app/access.log
  sync
done
gzip -c /var/log/app/access.log > /var/log/app/access.log.1.gz
rm -f /var/log/app/access.log
cat /var/log/app/access.log.1.gz > /dev/null
dd if=/dev/urandom of=/var/lib/app/catalog.dat bs=1M count=8 conv=fsync 2>/dev/null
cat > /usr/local/lib/worker.py <<'PY'
import time
buf = bytearray(24 << 20)
while True:
    for i in range(0, len(buf), 4096):
        buf[i] = (buf[i] + 1) & 255
    time.sleep(0.5)
PY
ln -sf "$(command -v python3)" /usr/local/bin/app-worker
/usr/local/bin/app-worker /usr/local/lib/worker.py &
( while :; do cat /var/lib/app/catalog.dat > /dev/null; sleep 1; done ) &
sleep 12
echo ONDUTY-READY
exec sleep infinity
