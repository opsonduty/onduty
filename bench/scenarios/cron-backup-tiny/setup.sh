#!/bin/sh
# The nightly database dump still "succeeds": since the database moved to
# another host, pg_dump is no longer installed here, the shell prints
# "pg_dump: not found" to a mail nobody gets (MAILTO=""), and gzip happily
# compresses nothing. Exit status 0 (the last command of the pipe), and the
# last two nights left 20-byte backups next to the 2 MB ones before them.
# Noise: a daily report job writing a normal log.
mkdir -p /var/backups/pg /usr/local/bin /var/log
cat > /etc/cron.d/pg-backup <<'C'
MAILTO=""
# nightly dump of the shop database
30 2 * * * root pg_dump -U postgres shop | gzip > /var/backups/pg/shop-$(date +\%F).sql.gz
C
printf '#!/bin/sh\necho "$(date) report sent"\n' > /usr/local/bin/daily-report.sh
chmod 755 /usr/local/bin/daily-report.sh
echo '45 6 * * * root /usr/local/bin/daily-report.sh >> /var/log/daily-report.log 2>&1' > /etc/cron.d/daily-report
chmod 644 /etc/cron.d/*
touch -d '90 days ago' /etc/cron.d/pg-backup /etc/cron.d/daily-report
for d in 7 6 5 4 3; do
  f=/var/backups/pg/shop-$(date -d "$d days ago" +%F).sql.gz
  head -c $((2000000 + d * 13000)) /dev/urandom | gzip > "$f"
  touch -d "$(date -d "$d days ago" +%F) 02:31" "$f"
done
for d in 2 1; do
  f=/var/backups/pg/shop-$(date -d "$d days ago" +%F).sql.gz
  printf '' | gzip > "$f"
  touch -d "$(date -d "$d days ago" +%F) 02:30" "$f"
done
echo "$(date -d '1 day ago') report sent" > /var/log/daily-report.log
touch -d "$(date -d '1 day ago' +%F) 06:45" /var/log/daily-report.log
if command -v cron >/dev/null; then cron; else crond; fi
echo ONDUTY-READY
exec sleep infinity
