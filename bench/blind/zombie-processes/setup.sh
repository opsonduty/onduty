#!/bin/sh
# A queue supervisor forks jobs but never wait()s for them: every finished
# job stays a <defunct> zombie under it, slowly eating the PID table.
sh -c 'for i in $(seq 1 60); do /usr/local/bin/queue-job 1 & done
       exec /usr/local/bin/queue-supervisor infinity' &
sleep 4
touch /tmp/onduty-ready
exec sleep infinity
