#!/bin/sh
# PHP session garbage collection is off (session.gc_probability=0, a common
# Debian/Ubuntu default that relies on a cron job that is not installed), so
# millions of tiny sess_* files exhausted the inodes of the filesystem that
# holds /var/lib/php/sessions. Plenty of bytes free, zero inodes free.
d=/var/lib/php/sessions
i=0
while (: >"$d/sess_$(printf '%08x' $i)0b1c2d3e4f5a6b7c8d9e") 2>/dev/null; do
  i=$((i + 1))
done
# The web app now fails to start sessions; this is what PHP logs.
mkdir -p /var/log/php
for m in 9 6 3 1; do
  echo "[$(date -u -d "-$m min" '+%d-%b-%Y %H:%M:%S') UTC] PHP Warning:  session_start(): open($d/sess_9f2c1e7a, O_RDWR) failed: No space left on device (28) in /var/www/shop/includes/session.php on line 14" >>/var/log/php/error.log
done
touch /tmp/onduty-ready
exec sleep infinity
