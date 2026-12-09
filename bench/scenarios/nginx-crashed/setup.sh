#!/bin/sh
# nginx is installed and expected to serve traffic, but refuses to start
# because of the broken config. Config-parse errors go to stderr (on a real
# host systemd puts them in the journal); here we append them to error.log.
nginx 2>>/var/log/nginx/error.log || true
touch /tmp/onduty-ready
exec sleep infinity
