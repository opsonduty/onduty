#!/bin/sh
# Someone left LOG_LEVEL=debug on after an incident; shop-worker now writes
# ~5 MB/s to /var/log/shop/debug.log and /var/log fills up within seconds.
mkdir -p /var/log/shop /usr/local/lib/shop
cat >/usr/local/bin/shop-worker <<'W'
#!/bin/sh
line="$(date -u '+%Y-%m-%dT%H:%M:%SZ') DEBUG [shop-worker] cache miss key=product:48213 ttl=0 payload={\"sku\":\"A-48213\",\"price\":\"19.90\",\"stock\":12,\"tags\":[\"sale\",\"summer\"]} trace=0f3a9c"
while :; do
  yes "$line" | head -c 1048576 >>/var/log/shop/debug.log 2>/dev/null
  sleep 0.2
done
W
chmod +x /usr/local/bin/shop-worker
LOG_LEVEL=debug /usr/local/bin/shop-worker &
# ready once /var/log is past 90%
for _ in $(seq 1 50); do
  use=$(df -P /var/log | awk 'NR==2 {gsub("%","",$5); print $5}')
  [ "${use:-0}" -ge 90 ] && break
  sleep 1
done
touch /tmp/onduty-ready
exec sleep infinity
