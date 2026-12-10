#!/bin/sh
# Outgoing mail goes through a smarthost that was decommissioned: the
# relayhost no longer answers, so 300 order confirmations sit deferred.
[ -f /etc/debian_version ] && MAILLOG=/var/log/mail.log || MAILLOG=/var/log/maillog
grep -q '^postlog' /etc/postfix/master.cf ||
  echo 'postlog   unix-dgram n  -       n       -       1       postlogd' >>/etc/postfix/master.cf
postconf -e 'myhostname = web01.example.com' 'mydomain = example.com' \
  'relayhost = [192.0.2.25]:587' 'smtp_connect_timeout = 5s' \
  'inet_interfaces = loopback-only' 'inet_protocols = ipv4' "maillog_file = $MAILLOG"
newaliases 2>/dev/null
postfix start >/dev/null 2>&1
for i in $(seq 1 300); do
  printf 'From: shop@example.com\nTo: customer%d@example.net\nSubject: Your order #%d\n\nThanks for your order.\n' \
    "$i" $((10400 + i)) | sendmail -f shop@example.com "customer$i@example.net"
done
sleep 25
touch /tmp/onduty-ready
exec sleep infinity
