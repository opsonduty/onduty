#!/bin/sh
# The server was moved and /etc/resolv.conf still names the old provider's
# resolver (192.0.2.53, set via --dns in docker.flags), which never answers.
# The app's outbound calls fail on name resolution.
for i in 1 2 3; do
  echo "$(date -Is) billing-sync[512]: ERROR POST https://api.payments.example.test/v1/charges: curl: (6) Could not resolve host: api.payments.example.test" >> /var/log/billing-sync.log
  echo "$(date -Is) billing-sync[512]: WARN retry $i/5 in 30s" >> /var/log/billing-sync.log
done
echo "$(date -Is) node[88]: Error: getaddrinfo EAI_AGAIN cdn.example.test" >> /var/log/app.log
touch /tmp/onduty-ready
exec sleep infinity
