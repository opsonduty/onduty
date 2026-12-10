#!/bin/sh
# The nightly report job lost its database password after a config change:
# it fails every night, but its output only goes to a log file nobody reads.
mkdir -p /usr/local/bin /var/reports
cat >/usr/local/bin/sales-report.sh <<'S'
#!/bin/sh
echo "$(date) starting sales report"
psql -h db.internal -U reports -c 'select 1' >/var/reports/sales.csv || { echo "ERROR: report query failed"; exit 1; }
S
chmod 755 /usr/local/bin/sales-report.sh
echo '15 1 * * * root /usr/local/bin/sales-report.sh >> /var/log/sales-report.log 2>&1' >/etc/cron.d/sales-report
for d in 3 2 1; do
  {
    echo "$(date -d "-$d days" '+%a %b %e 01:15:01 UTC %Y') starting sales report"
    echo "/usr/local/bin/sales-report.sh: 3: psql: not found"
    echo "ERROR: report query failed"
  } >>/var/log/sales-report.log
done
touch -d '-1 day' /var/log/sales-report.log
if command -v cron >/dev/null; then cron; else crond; fi
touch /tmp/onduty-ready
exec sleep infinity
