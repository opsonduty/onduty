#!/bin/sh
# Someone "hardened" /etc/resolv.conf to point at the old office DNS server,
# which no longer exists. Every outbound lookup now times out.
printf '# managed by ops - do not edit\nnameserver 192.0.2.53\noptions timeout:2 attempts:1\n' >/etc/resolv.conf
mkdir -p /var/log/shop
(
  while :; do
    out=$(curl -sS -m 5 -o /dev/null https://api.payments.example.com/v1/health 2>&1)
    echo "$(date -u '+%Y-%m-%dT%H:%M:%SZ') ERROR payment gateway health check failed: $out" >>/var/log/shop/app.log
    sleep 5
  done
) &
sleep 8
touch /tmp/onduty-ready
exec sleep infinity
