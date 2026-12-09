#!/bin/sh
# A healthy web server with the everyday noise of a real one. onduty must
# report nothing: warnings, handled errors and a half-full disk are normal.
mkdir -p /etc/ssl/www /var/log/nginx
openssl req -x509 -newkey rsa:2048 -nodes -days 90 -subj "/CN=www.example.test" \
  -keyout /etc/ssl/www/privkey.pem -out /etc/ssl/www/fullchain.pem 2>/dev/null

# Noise in nginx's own log (non-fatal levels) before it starts.
cat >> /var/log/nginx/error.log <<'LOG'
2026/12/01 03:12:44 [warn] 811#811: conflicting server name "www.example.test" on 0.0.0.0:8443, ignored
2026/12/02 14:03:10 [error] 812#812: *4411 open() "/usr/share/nginx/html/wp-login.php" failed (2: No such file or directory), client: 203.0.113.50
2026/12/03 09:41:27 [error] 812#812: *9812 upstream timed out (110: Connection timed out) while reading response header from upstream
LOG
nginx

# Application log with WARN/ERROR lines that were handled.
for i in 1 2 3 4 5; do
  echo "$(date -Is) app[42]: INFO request ok path=/api/items status=200 ms=12" >> /var/log/app.log
  echo "$(date -Is) app[42]: WARN cache miss key=items:$i" >> /var/log/app.log
done
echo "$(date -Is) app[42]: ERROR upstream connect failed (attempt 1/3), retrying" >> /var/log/app.log
echo "$(date -Is) app[42]: INFO upstream recovered on attempt 2" >> /var/log/app.log

# Half-full data volume (64 MiB tmpfs, see docker.flags).
dd if=/dev/zero of=/data/uploads.bin bs=1M count=32 2>/dev/null

touch /tmp/onduty-ready
exec sleep infinity
