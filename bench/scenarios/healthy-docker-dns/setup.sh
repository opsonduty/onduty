#!/bin/sh
# A container on a user-defined (compose) network: resolv.conf says
# nameserver 127.0.0.11, Docker's embedded DNS, which listens on a random
# port behind a NAT rule (nothing on :53). DNS works: report nothing.
grep -q '^nameserver 127.0.0.11' /etc/resolv.conf || echo "WARNING: not on a user-defined network" >&2
echo "$(date -Is) app[7]: INFO started" >> /var/log/app.log
touch /tmp/onduty-ready
exec sleep infinity
