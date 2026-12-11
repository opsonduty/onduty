#!/bin/sh
# The nightly web root archive stopped five days ago and nothing said so: a
# run was killed half-way (the server was rebooted during it) and left its
# lock file behind. Every night since, the script sees the lock, assumes a
# run is still going and exits 0 without a word. The archives in
# /srv/backup/www stop at five days ago.
# Noise: the old archives are a normal size, a weekly job is days old as it
# should be.
mkdir -p /srv/backup/www /var/www/shop /usr/local/bin /srv/archive
for i in 1 2 3; do head -c 200000 /dev/urandom > /var/www/shop/asset$i.bin; done
cat > /usr/local/bin/site-backup.sh <<'S'
#!/bin/sh
# Nightly archive of the web root.
DEST=/srv/backup/www
LOCK=/var/run/site-backup.lock
if [ -e "$LOCK" ]; then exit 0; fi   # previous run still going
touch "$LOCK"
tar czf "$DEST/www-$(date +%F).tar.gz" -C /var/www . 2>/dev/null
rm -f "$LOCK"
S
chmod 755 /usr/local/bin/site-backup.sh
echo '15 1 * * * root /usr/local/bin/site-backup.sh' > /etc/cron.d/site-backup
echo '0 4 * * 0 root tar czf /srv/archive/logs-$(date +\%G-\%V).tar.gz /var/log >/dev/null 2>&1' > /etc/cron.d/weekly-archive
chmod 644 /etc/cron.d/*
touch -d '120 days ago' /etc/cron.d/site-backup /etc/cron.d/weekly-archive
for d in 12 11 10 9 8 7 6 5; do
  f=/srv/backup/www/www-$(date -d "$d days ago" +%F).tar.gz
  tar czf "$f" -C /var/www . 2>/dev/null
  touch -d "$(date -d "$d days ago" +%F) 01:16" "$f"
done
touch -d "$(date -d '4 days ago' +%F) 01:15" /var/run/site-backup.lock
f=/srv/archive/logs-$(date -d '3 days ago' +%G-%V).tar.gz
tar czf "$f" /etc/hostname 2>/dev/null
touch -d "$(date -d '3 days ago' +%F) 04:00" "$f"
if command -v cron >/dev/null; then cron; else crond; fi
echo ONDUTY-READY
exec sleep infinity
