#!/bin/sh
# A stuck worker spins at 100% CPU forever.
/usr/local/bin/report-worker &
sleep 2
touch /tmp/onduty-ready
exec sleep infinity
