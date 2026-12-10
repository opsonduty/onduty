#!/bin/sh
# The VM was restored from a snapshot and its clock is ~2 h behind; a new
# cloud firewall rule blocks outbound UDP/123, so chronyd cannot reach any
# NTP server and never corrects it. Outbound TLS now fails with
# "certificate is not yet valid". (The bench cannot move the real clock:
# chronyd really is unsynchronised, the TLS errors are what the app logged.)
if [ -f /etc/debian_version ]; then
  CONF=/etc/chrony/chrony.conf; SYSLOG=/var/log/syslog
else
  CONF=/etc/chrony.conf; SYSLOG=/var/log/messages
fi
cat >"$CONF" <<C
server 192.0.2.123 iburst
server 192.0.2.124 iburst
driftfile /var/lib/chrony/chrony.drift
makestep 1.0 3
logdir /var/log/chrony
C
mkdir -p /var/log/chrony /var/lib/chrony /run/chrony
chronyd -x -l /var/log/chrony/chronyd.log 2>/dev/null
H=$(hostname)
ts() { date -d "$1" '+%b %e %H:%M:%S'; }
{
  echo "$(ts '-50 min') $H chronyd[611]: chronyd version 4.3 starting (+CMDMON +NTP +REFCLOCK +RTC +PRIVDROP +SCFILTER +SIGND +ASYNCDNS +NTS +SECHASH +IPV6 -DEBUG)"
  echo "$(ts '-50 min') $H chronyd[611]: Loaded seccomp filter (level 1)"
  echo "$(ts '-35 min') $H chronyd[611]: Can't synchronise: no selectable sources"
} >>"$SYSLOG"
mkdir -p /var/log/shop
for m in 30 20 10 5 2; do
  now=$(date -u -d "-$m min -2 hours" '+%Y-%m-%dT%H:%M:%SZ')
  nb=$(date -u -d "-$m min -1 hour" '+%Y-%m-%dT%H:%M:%SZ')
  echo "$now ERROR payment sync failed: Post \"https://api.payments.example.com/v1/charges\": tls: failed to verify certificate: x509: certificate has expired or is not yet valid: current time $now is before $nb" >>/var/log/shop/app.log
  echo "$now ERROR webhook delivery failed: curl: (60) SSL certificate problem: certificate is not yet valid" >>/var/log/shop/app.log
done
sleep 3
touch /tmp/onduty-ready
exec sleep infinity
