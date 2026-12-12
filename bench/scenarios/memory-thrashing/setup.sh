#!/bin/sh
# Thrashing without an OOM kill: a search indexer maps its 112 MiB index
# and reads it at random, page by page, inside a 64 MiB memory limit (docker.flags).
# Nothing is killed (file pages can always be dropped), but every pass
# evicts the pages the next pass needs: the kernel spends its time
# refaulting them from disk and the indexer stalls on major faults.
# Noise: a small, well-fed web worker that touches 8 MiB of its own memory.
mkdir -p /var/lib/search /usr/local/bin /var/log
# Written 8 MiB at a time, each chunk synced: 112 MiB of dirty pages at once
# would not fit in the limit either.
for i in $(seq 0 13); do
  dd if=/dev/urandom of=/var/lib/search/index.dat bs=1M count=8 seek=$((i * 8)) conv=notrunc,fsync 2>/dev/null
done
cat > /usr/local/lib/indexer.py <<'PY'
import mmap, random, sys
f = open(sys.argv[1], "rb")
m = mmap.mmap(f.fileno(), 0, prot=mmap.PROT_READ)
# mmap.madvise is Python 3.8+; EL8 and CentOS 7 ship 3.6, where the
# kernel's default readahead still makes it thrash.
if hasattr(m, "madvise"):
    m.madvise(mmap.MADV_RANDOM)
pages = len(m) // 4096
s = 0
while True:
    s += m[random.randrange(pages) * 4096]
PY
cat > /usr/local/lib/worker.py <<'PY'
import time
buf = bytearray(8 << 20)
while True:
    for i in range(0, len(buf), 4096):
        buf[i] = (buf[i] + 1) & 255
    time.sleep(1)
PY
py=$(command -v python3)
ln -sf "$py" /usr/local/bin/search-indexer
ln -sf "$py" /usr/local/bin/web-worker
/usr/local/bin/web-worker /usr/local/lib/worker.py &
/usr/local/bin/search-indexer /usr/local/lib/indexer.py /var/lib/search/index.dat &
indexer=$!
echo "$(date -Is) indexer[$indexer]: started full reindex of /var/lib/search/index.dat" >> /var/log/app.log
sleep 15
# An indexer that died is a broken scenario, not a miss: never ready.
kill -0 "$indexer" 2>/dev/null || { echo "search-indexer exited" >&2; exec sleep infinity; }
echo ONDUTY-READY
exec sleep infinity
