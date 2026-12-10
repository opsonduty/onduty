#!/bin/sh
# apache starts first and takes port 80; nginx then fails with
# "bind() to 0.0.0.0:80 failed (98: Address already in use)".
if command -v apache2ctl >/dev/null; then apache2ctl start; else httpd; fi
sleep 1
mkdir -p /var/log/nginx
nginx 2>>/var/log/nginx/error.log || true
touch /tmp/onduty-ready
exec sleep infinity
