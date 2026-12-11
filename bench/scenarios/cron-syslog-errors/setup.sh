#!/bin/sh
# The hourly invoice upload fails every hour: sftp is not installed since
# the server was rebuilt. The job pipes its output to logger -t
# sync-invoices, so the errors land in syslog, where nobody looks, and cron
# sees a successful pipe.
# Noise: another hourly job logging under its own tag, all fine, and an
# old error of it from days ago.
mkdir -p /usr/local/bin /etc/sync-invoices /var/log
cat > /usr/local/bin/sync-invoices.sh <<'S'
#!/bin/sh
echo "starting invoice sync"
if ! sftp -b /etc/sync-invoices/batch billing@sftp.partner.example; then
  echo "ERROR: upload to sftp.partner.example failed, invoices not sent"
  exit 1
fi
echo "invoices sent"
S
printf '#!/bin/sh\necho "cache warmed: 120 urls in 4.2s"\n' > /usr/local/bin/cache-warm.sh
chmod 755 /usr/local/bin/*.sh
cat > /etc/cron.d/billing <<'C'
0 * * * * root /usr/local/bin/sync-invoices.sh 2>&1 | logger -t sync-invoices
20 * * * * root /usr/local/bin/cache-warm.sh 2>&1 | logger -t cache-warm
C
chmod 644 /etc/cron.d/billing
touch -d '30 days ago' /etc/cron.d/billing
# What rsyslog wrote: Debian/Ubuntu to /var/log/syslog (RFC 3339 times),
# RHEL-family to /var/log/messages (traditional times).
if [ -f /etc/debian_version ]; then
  log=/var/log/syslog; fmt='+%Y-%m-%dT%H:%M:%S.000000+00:00'
else
  log=/var/log/messages; fmt='+%b %e %H:%M:%S'
fi
h=$(hostname)
emit() { # emit <time spec> <tag> <pid>: stdin lines
  t=$(date -d "$1" "$fmt"); while IFS= read -r l; do echo "$t $h $2[$3]: $l"; done >> $log
}
echo "upstream timeout after 30s" | emit '3 days ago' cache-warm 4410
echo "ERROR: warmup failed" | emit '3 days ago' cache-warm 4410
for hr in 3 2 1; do
  /usr/local/bin/sync-invoices.sh 2>&1 | emit "$hr hours ago" sync-invoices $((7000 + hr))
  /usr/local/bin/cache-warm.sh 2>&1 | emit "$hr hours ago 20 minutes ago" cache-warm $((7100 + hr))
done
if command -v cron >/dev/null; then cron; else crond; fi
echo ONDUTY-READY
exec sleep infinity
