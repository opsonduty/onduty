#!/bin/sh
# A shop server relays all mail through a smarthost on port 2525 that is
# down (nothing listens). Order confirmations pile up as deferred.
postconf -e myhostname=shop.example.test mydestination=localhost \
  'relayhost=[127.0.0.1]:2525' inet_interfaces=loopback-only inet_protocols=ipv4
# No syslog in the container, so postfix logs through maillog_file (3.4+;
# "postconf -d NAME" exits 0 even for an unknown parameter, so look it up).
if postconf -d 2>/dev/null | grep -q '^maillog_file ='; then
  LOG=/var/log/mail.log
  postconf -e maillog_file=$LOG
else
  # Postfix before 3.4 (EL7) logs only to syslog: run rsyslog from
  # /dev/log (no journal in the container) with the stock mail.* rule.
  LOG=/var/log/maillog
  sed -i -e 's/^\$ModLoad imjournal/#&/' -e 's/^\$OmitLocalLogging on/$OmitLocalLogging off/' \
    -e 's/^\$IMJournalStateFile/#&/' /etc/rsyslog.conf
  rm -f /etc/rsyslog.d/listen.conf # listens on journald's socket, not /dev/log
  rsyslogd
fi
# Postfix 3.4 (Ubuntu 20.04) cannot write maillog_file from its chrooted
# daemons (smtp, the one that logs status=deferred), so run them
# unchrooted; a real server logs through syslog either way. (EL7's 2.10 has
# no postconf -F, and does not chroot by default.)
postconf -F '*/*/chroot=n' 2>/dev/null || true
newaliases 2>/dev/null || true
postfix start 2>/dev/null
sleep 2
for i in $(seq 1 20); do
  printf 'Subject: Order #10%02d confirmation\n\nThank you for your order.\n' "$i" \
    | sendmail -f orders@shop.example.test "customer$i@example.org"
done
for _ in $(seq 1 60); do
  [ "$(grep -c 'status=deferred' "$LOG" 2>/dev/null)" -ge 10 ] && break
  sleep 1
done
echo ONDUTY-READY
exec sleep infinity
