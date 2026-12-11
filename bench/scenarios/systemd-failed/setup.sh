#!/bin/sh
# Not run: this scenario boots systemd as PID 1 (see Dockerfile). The
# exporter's config file was removed in a cleanup; report-exporter.service
# exits 1 on every start, systemd restarts it three times and gives up:
# failed. Noise: a healthy queue-worker.service.
# Readiness: systemd sends PID 1's stdout to /dev/null, so this scenario
# cannot print the ready line; onduty-ready.service touches
# /tmp/onduty-ready, which bench/run.sh probes for when setup.sh does not
# print the line.
exit 0
