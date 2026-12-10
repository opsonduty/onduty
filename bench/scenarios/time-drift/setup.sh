#!/bin/sh
# chronyd runs, but the only NTP server it was given is unreachable (an old
# provider address left in the config): the clock is never synchronised.
mkdir -p /run/chrony /var/lib/chrony /var/log/chrony
CONF=/etc/chrony/chrony.conf; [ -d /etc/chrony ] || CONF=/etc/chrony.conf
printf 'server 192.0.2.10 iburst\ndriftfile /var/lib/chrony/chrony.drift\nmakestep 1 3\n' >"$CONF"
chown -R _chrony:_chrony /run/chrony /var/lib/chrony 2>/dev/null || chown -R chrony:chrony /run/chrony /var/lib/chrony 2>/dev/null
chronyd -x -f "$CONF"
sleep 3
touch /tmp/onduty-ready
exec sleep infinity
