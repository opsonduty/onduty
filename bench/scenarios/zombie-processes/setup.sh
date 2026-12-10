#!/bin/sh
# A home-made job runner forks a child per job and never wait()s for them:
# every finished job stays behind as a zombie under queue-worker.
# The jobs finish after the runner has exec'd into queue-worker, which never reaps them.
sh -c 'for i in 1 2 3 4 5 6 7 8 9 10 11 12; do sleep 1 & done; exec /usr/local/bin/queue-worker infinity' &
sleep 3
touch /tmp/onduty-ready
exec sleep infinity
