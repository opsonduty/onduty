#!/bin/sh
# A stuck worker spins at 100% CPU forever.
/usr/local/bin/report-worker &
sleep 2
echo ONDUTY-READY
exec sleep infinity
