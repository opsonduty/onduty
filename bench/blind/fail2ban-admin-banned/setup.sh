#!/bin/sh
# The admin's password was rotated; their SSH client kept retrying the old
# one from the office IP. fail2ban banned that IP, and ignoreip never listed
# it: the admin is locked out of their own server. No attack is happening.
[ -f /etc/debian_version ] && AUTH=/var/log/auth.log || AUTH=/var/log/secure
ADMIN=198.51.100.7
H=$(hostname)
ts() { date -d "$1" '+%b %e %H:%M:%S'; }
{
  echo "$(ts '-26 hours') $H sshd[1102]: Accepted password for admin from $ADMIN port 50122 ssh2"
  echo "$(ts '-26 hours') $H sshd[1102]: pam_unix(sshd:session): session opened for user admin(uid=1000) by (uid=0)"
  echo "$(ts '-3 hours') $H sshd[1530]: Accepted password for admin from $ADMIN port 50811 ssh2"
  echo "$(ts '-3 hours') $H passwd[1544]: pam_unix(passwd:chauthtok): password changed for admin"
} >>"$AUTH"
cat >/etc/fail2ban/fail2ban.local <<C
[Definition]
logtarget = /var/log/fail2ban.log
C
cat >/etc/fail2ban/jail.local <<C
[DEFAULT]
bantime  = 1h
findtime = 10m
maxretry = 5
banaction = nftables-multiport
banaction_allports = nftables-allports
ignoreip = 127.0.0.1/8 ::1

[sshd]
enabled = true
backend = polling
port    = ssh
logpath = $AUTH
C
mkdir -p /run/fail2ban
fail2ban-client -x start >/dev/null 2>&1
sleep 3
p=51300
for _ in 1 2 3 4 5 6; do
  p=$((p + 7))
  echo "$(ts now) $H sshd[1720]: Failed password for admin from $ADMIN port $p ssh2" >>"$AUTH"
  sleep 1
done
for _ in $(seq 1 20); do
  fail2ban-client status sshd 2>/dev/null | grep -q "$ADMIN" && break
  sleep 1
done
touch /tmp/onduty-ready
exec sleep infinity
