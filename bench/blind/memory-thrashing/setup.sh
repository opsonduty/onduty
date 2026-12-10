#!/bin/sh
# The host has no swap, so "swap thrashing" shows up as its swapless twin:
# a report builder holds ~110 MB of anonymous memory in a 256 MB limit and
# random-reads a 250 MB mmapped catalog that cannot fit in what is left.
# Every access is a major fault: memory pressure stalls, the box crawls.
mkdir -p /opt/reports /var/lib/shop
# written with O_DIRECT so the copy does not itself fill the page cache
dd if=/dev/urandom of=/var/lib/shop/catalog-export.csv bs=1M count=250 oflag=direct status=none
cat >/opt/reports/build_report.py <<'P'
import mmap, random
buf = bytearray(110 * 1024 * 1024)
for i in range(0, len(buf), 4096):
    buf[i] = 1
f = open("/var/lib/shop/catalog-export.csv", "rb")
m = mmap.mmap(f.fileno(), 0, prot=mmap.PROT_READ)
pages = len(m) // 4096
total = 0
while True:
    for _ in range(2000):
        total += m[random.randrange(pages) * 4096]
    for i in range(0, len(buf), 4096 * 64):
        buf[i] = (buf[i] + 1) & 0xFF
P
python3 /opt/reports/build_report.py &
sleep 20
touch /tmp/onduty-ready
exec sleep infinity
