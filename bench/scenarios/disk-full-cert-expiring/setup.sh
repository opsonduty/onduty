#!/bin/sh
# Two unrelated problems on one box, plus noise:
#   1. /srv/uploads (32 MiB tmpfs) is 100% full.
#   2. The api.example.test certificate expires in 5 days.
# Noise that must NOT be reported: /var/cache/app at ~89%, a www cert valid
# for 200 days, nginx running with [error] lines, app ENOSPC errors.
mkdir -p /etc/ssl/api /etc/ssl/www /var/log/nginx
openssl req -x509 -newkey rsa:2048 -nodes -days 5 -subj "/CN=api.example.test" \
  -keyout /etc/ssl/api/privkey.pem -out /etc/ssl/api/fullchain.pem 2>/dev/null
openssl req -x509 -newkey rsa:2048 -nodes -days 200 -subj "/CN=www.example.test" \
  -keyout /etc/ssl/www/privkey.pem -out /etc/ssl/www/fullchain.pem 2>/dev/null

dd if=/dev/zero of=/srv/uploads/import-2026-12.tar bs=1M 2>/dev/null || true
dd if=/dev/zero of=/var/cache/app/thumbs.db bs=1M count=57 2>/dev/null

cat >> /var/log/nginx/error.log <<'LOG'
2026/12/08 22:10:01 [error] 812#812: *1201 open() "/srv/uploads/.env" failed (2: No such file or directory), client: 198.51.100.23
2026/12/09 01:15:44 [error] 812#812: *1730 client intended to send too large body: 104857600 bytes
2026/12/09 06:02:13 [warn] 812#812: *2001 an upstream response is buffered to a temporary file
LOG
nginx
for i in 1 2 3; do
  echo "$(date -Is) uploader[77]: ERROR write /srv/uploads/tmp-$i.part: no space left on device" >> /var/log/app.log
  echo "$(date -Is) uploader[77]: WARN retry in 30s" >> /var/log/app.log
done
touch /tmp/onduty-ready
exec sleep infinity
