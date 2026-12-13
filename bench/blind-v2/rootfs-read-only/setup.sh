#!/bin/sh
# After I/O errors on the virtual disk the kernel remounted the root
# filesystem read-only (errors=remount-ro). nginx still serves cached static
# pages, so the site looks up, but nothing can be written: no uploads, no
# sessions (logins fail), no order exports. Only tmpfs mounts are writable.
# (docker.flags: --read-only, with tmpfs for /run, /tmp and /var/log)
mkdir -p /var/log/nginx /var/log/shop /tmp/nginx
# nginx's temp dirs live under /tmp (conf.d/00-temp.conf, from the image)
nginx
nohup /usr/local/bin/shop-worker >/dev/null 2>&1 &
# visitors: the cached static pages still load
for _ in $(seq 1 5); do curl -s -o /dev/null -H 'Host: shop.example.com' http://127.0.0.1/; done
sleep 6
echo ONDUTY-READY
exec sleep infinity
