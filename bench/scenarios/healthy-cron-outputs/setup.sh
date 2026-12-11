#!/bin/sh
# Cron jobs that leave things behind, all fine. Report nothing.
# - a nightly dump with dated backups of a normal, slowly growing size,
#   the newest from last night; its error log is written only on failure
#   and was last touched 40 days ago
# - a weekly archive whose newest file is 4 days old (it runs on Sundays)
# - jobs that checksum or remove old backups: they do not write them
# - a Redis snapshot being written right now: small, but in progress
# - an hourly job logging to syslog (logger -t) that failed 3 days ago and
#   has been fine since
# - root's mailbox with cron mail: all read, or unread but without errors
mkdir -p /usr/local/bin /var/backups/sql /var/backups/redis /srv/archive /var/log /var/mail
cat > /usr/local/bin/nightly-dump.sh <<'S'
#!/bin/sh
OUT=/var/backups/sql
if ! mysqldump --single-transaction app | gzip > "$OUT/app-$(date +%F).sql.gz"; then
  echo "$(date) dump failed" >> /var/log/nightly-dump-errors.log
fi
S
printf '#!/bin/sh\necho "cache warmed: 80 urls in 3.1s"\n' > /usr/local/bin/cache-warm.sh
printf '#!/bin/sh\ndf -h\n' > /usr/local/bin/disk-report.sh
chmod 755 /usr/local/bin/*.sh
cat > /etc/cron.d/jobs <<'C'
MAILTO=root
30 2 * * * root /usr/local/bin/nightly-dump.sh
0 4 * * 0 root tar czf /srv/archive/www-$(date +\%G-\%V).tar.gz /var/www >/dev/null 2>&1
*/15 * * * * root redis-cli --rdb /var/backups/redis/dump-$(date +\%H\%M).rdb >/dev/null 2>&1
45 2 * * * root sha256sum /var/backups/sql/app-$(date +\%F).sql.gz > /var/backups/sql/SHA256SUMS
15 5 * * * root rm -f /var/backups/sql/app-$(date -d '30 days ago' +\%F).sql.gz
40 * * * * root /usr/local/bin/cache-warm.sh 2>&1 | logger -t cache-warm
0 7 * * * root /usr/local/bin/disk-report.sh
C
chmod 644 /etc/cron.d/jobs
touch -d '60 days ago' /etc/cron.d/jobs
for d in 6 5 4 3 2 1; do
  f=/var/backups/sql/app-$(date -d "$d days ago" +%F).sql.gz
  head -c $((900000 - d * 5000)) /dev/urandom | gzip > "$f"
  touch -d "$(date -d "$d days ago" +%F) 02:31" "$f"
done
y=/var/backups/sql/app-$(date -d '1 day ago' +%F).sql.gz
sha256sum "$y" > /var/backups/sql/SHA256SUMS; touch -d "$(date -d '1 day ago' +%F) 02:45" /var/backups/sql/SHA256SUMS
echo "$(date -d '40 days ago') dump failed" > /var/log/nightly-dump-errors.log
touch -d '40 days ago' /var/log/nightly-dump-errors.log
for w in 2 1; do
  f=/srv/archive/www-$(date -d "$((w * 7 - 3)) days ago" +%G-%V).tar.gz
  tar czf "$f" /etc/hostname 2>/dev/null
  touch -d "$(date -d "$((w * 7 - 3)) days ago" +%F) 04:00" "$f"
done
for m in 45 30 15; do
  f=/var/backups/redis/dump-$(date -d "$m minutes ago" +%H%M).rdb
  head -c 300000 /dev/urandom > "$f"; touch -d "$m minutes ago" "$f"
done
: > /var/backups/redis/dump-$(date +%H%M).rdb
if [ -f /etc/debian_version ]; then
  log=/var/log/syslog; fmt='+%Y-%m-%dT%H:%M:%S.000000+00:00'
else
  log=/var/log/messages; fmt='+%b %e %H:%M:%S'
fi
h=$(hostname)
emit() { t=$(date -d "$1" "$fmt"); while IFS= read -r l; do echo "$t $h $2[$3]: $l"; done >> $log; }
printf 'upstream timeout after 30s\nERROR: warmup failed\n' | emit '3 days ago' cache-warm 4410
for hr in 3 2 1; do /usr/local/bin/cache-warm.sh | emit "$hr hours ago" cache-warm $((7100 + hr)); done
mbox=/var/mail/root
cronmail() { # <days ago> <command> <status>, body on stdin
  d=$(date -d "$1 days ago" '+%F 07:00')
  { echo "From root@$h  $(date -d "$d" '+%a %b %e %H:%M:%S %Y')"
    echo "From: root@$h (Cron Daemon)"; echo "To: root@$h"
    echo "Subject: Cron <root@$h> $2"; echo "Date: $(date -d "$d" -R)"
    [ -n "$3" ] && echo "Status: $3"
    echo; cat; echo; } >> $mbox
}
for d in 9 8; do echo "mysqldump: Got error: 2002: Can't connect to local MySQL server" | cronmail $d /usr/local/bin/nightly-dump.sh RO; done
for d in 5 4 3 2 1; do df -h / | cronmail $d /usr/local/bin/disk-report.sh ""; done
chown root:mail $mbox 2>/dev/null; chmod 600 $mbox
if command -v cron >/dev/null; then cron; else crond; fi
echo ONDUTY-READY
exec sleep infinity
