#!/bin/sh
# Installing vendor-agent hung in its post-install script (it waits forever
# for a license server). The package manager never exits and keeps its lock,
# so every later install/upgrade - including the admin trying to remove it - fails.
LOG=/var/log/pkg-maintenance.log
if [ -f /etc/debian_version ]; then
  dpkg -i /opt/vendor-agent_2.4.1_all.deb >>/var/log/vendor-agent-install.log 2>&1 &
  sleep 3
  update() { apt-get -y install unattended-upgrades; }
else
  dnf -y --disablerepo='*' install /opt/vendor-agent-2.4.1-1.noarch.rpm >>/var/log/vendor-agent-install.log 2>&1 &
  sleep 8
  # the admin tried to get rid of the stuck agent
  update() { timeout 10 dnf -y --disablerepo='*' remove vendor-agent; rpm -e vendor-agent; }
fi
echo "=== $(date -u) package maintenance ===" >>"$LOG"
update >>"$LOG" 2>&1
echo "=== package maintenance exit $? ===" >>"$LOG"
touch /tmp/onduty-ready
exec sleep infinity
