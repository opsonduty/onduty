#!/bin/sh
# A shop server relays all mail through a smarthost on port 2525 that is
# down (nothing listens). Order confirmations pile up as deferred.
postconf -e myhostname=shop.example.test mydestination=localhost \
  'relayhost=[127.0.0.1]:2525' inet_interfaces=loopback-only inet_protocols=ipv4 \
  maillog_file=/var/log/mail.log
# No syslog in the container, so postfix logs through maillog_file. Postfix
# 3.4 (Ubuntu 20.04) cannot do that from its chrooted daemons (smtp, the one
# that logs status=deferred), so run them unchrooted; a real server logs
# through syslog either way.
postconf -F '*/*/chroot=n'
newaliases 2>/dev/null || true
postfix start 2>/dev/null
sleep 2
for i in $(seq 1 20); do
  printf 'Subject: Order #10%02d confirmation\n\nThank you for your order.\n' "$i" \
    | sendmail -f orders@shop.example.test "customer$i@example.org"
done
for _ in $(seq 1 60); do
  [ "$(grep -c 'status=deferred' /var/log/mail.log 2>/dev/null)" -ge 10 ] && break
  sleep 1
done
echo ONDUTY-READY
exec sleep infinity
