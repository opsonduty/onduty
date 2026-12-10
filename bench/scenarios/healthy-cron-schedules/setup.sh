#!/bin/sh
# Hourly jobs that only run on some days, like "0 * * * 1-5". Between their
# run days their output is days old, and that is normal. The schedules are
# built from today's date so the gap always covers today, and no job fires
# while the benchmark runs. Report nothing.
mkdir -p /usr/local/bin
for j in report billing digest; do
  printf '#!/bin/sh\necho "%s done"\n' "$j" > /usr/local/bin/$j.sh
  chmod 755 /usr/local/bin/$j.sh
done
today=$(date +%w)
days=""
for i in 2 3 4 5 6; do days="$days${days:+,}$(( (today + 7 - i) % 7 ))"; done   # every day but today and yesterday
dom=$(date -d '10 days ago' +%-d)
wday=$(( (today + 4) % 7 ))
cat > /etc/cron.d/shop <<CRON
# hourly, five days a week (not today, not yesterday)
0 * * * $days root /usr/local/bin/report.sh >> /var/log/report.log 2>&1
# hourly, on one day of the month (10 days ago)
15 * $dom * * root /usr/local/bin/billing.sh >> /var/log/billing.log 2>&1
# every two hours, one day a week (three days ago)
30 */2 * * $wday root /usr/local/bin/digest.sh >> /var/log/digest.log 2>&1
CRON
chmod 644 /etc/cron.d/shop
touch -d '60 days ago' /etc/cron.d/shop
echo "report done" > /var/log/report.log;   touch -d "$(date -d '2 days ago' +%F) 23:00" /var/log/report.log
echo "billing done" > /var/log/billing.log; touch -d "$(date -d '10 days ago' +%F) 23:15" /var/log/billing.log
echo "digest done" > /var/log/digest.log;   touch -d "$(date -d '3 days ago' +%F) 22:30" /var/log/digest.log
if command -v cron >/dev/null; then cron; else crond; fi
touch /tmp/onduty-ready
exec sleep infinity
