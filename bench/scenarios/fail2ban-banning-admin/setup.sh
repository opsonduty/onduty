#!/bin/sh
# The admin's laptop offered three stale keys before the right one, on a
# day with a typo'd password too: fail2ban's sshd jail banned the office IP,
# which has logged in successfully every day. A real attacker is banned too.
if [ -f /etc/debian_version ]; then AUTH=/var/log/auth.log; else AUTH=/var/log/secure; fi
ADMIN=198.51.100.23; BOT=203.0.113.99
ts() { date -d "$1" '+%b %e %H:%M:%S'; }
f2b() { date -d "$1" '+%Y-%m-%d %H:%M:%S,123'; }
{
  for d in 3 2 1; do
    echo "$(ts "-$d days") web1 sshd[$((1000+d))]: Accepted publickey for deploy from $ADMIN port 5$d$d$d$d ssh2: ED25519 SHA256:abc"
  done
  for i in 1 2 3 4 5 6; do
    echo "$(ts '-3 hours') web1 sshd[2$i]: Failed password for invalid user admin from $BOT port 4000$i ssh2"
  done
  for i in 1 2 3; do
    echo "$(ts '-40 minutes') web1 sshd[3$i]: Failed password for deploy from $ADMIN port 6000$i ssh2"
  done
} >>"$AUTH"
{
  echo "$(f2b '-3 days') fail2ban.server        [811]: INFO    Starting Fail2ban v1.0.2"
  echo "$(f2b '-3 days') fail2ban.jail          [811]: INFO    Jail 'sshd' started"
  for i in 1 2 3 4 5 6; do echo "$(f2b '-3 hours') fail2ban.filter        [811]: INFO    [sshd] Found $BOT - $(date '+%Y-%m-%d %H:%M:%S')"; done
  echo "$(f2b '-3 hours') fail2ban.actions       [811]: NOTICE  [sshd] Ban $BOT"
  for i in 1 2 3; do echo "$(f2b '-40 minutes') fail2ban.filter        [811]: INFO    [sshd] Found $ADMIN - $(date '+%Y-%m-%d %H:%M:%S')"; done
  echo "$(f2b '-40 minutes') fail2ban.actions       [811]: NOTICE  [sshd] Ban $ADMIN"
} >>/var/log/fail2ban.log
touch /tmp/onduty-ready
exec sleep infinity
