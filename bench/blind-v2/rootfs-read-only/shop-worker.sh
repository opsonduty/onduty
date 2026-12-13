#!/bin/sh
# The shop's background worker: writes page cache, order exports and
# sessions to disk every few seconds and logs what fails.
LOG=/var/log/shop/worker.log
while :; do
  ts=$(date '+%Y-%m-%d %H:%M:%S')
  for f in /var/www/shop/wp-content/cache/page-$$.html /var/spool/shop/order-export-$(date +%s).csv /var/lib/php/sessions/sess_$(date +%s%N); do
    if ! err=$(sh -c "echo data >'$f'" 2>&1); then
      echo "[$ts] ERROR shop-worker: cannot write $f: ${err##*: }" >>$LOG
    fi
  done
  sleep 5
done
