#!/bin/sh
# Nine days ago a cleanup removed the MariaDB client tools. The nightly
# backup cron job still "runs" every night, but mysqldump is gone, its
# output goes to /dev/null, and gzip happily writes a 20-byte empty archive.
H=$(hostname)
ts() { date -d "$1" '+%b %e %H:%M:%S'; }
if [ -f /etc/debian_version ]; then
  CRONLOG=/var/log/syslog; TAG=CRON
  mkdir -p /var/log/apt
  {
    echo ""
    echo "Start-Date: $(date -d '9 days ago 11:04:12' '+%Y-%m-%d  %H:%M:%S')"
    echo "Commandline: apt-get autoremove --purge"
    echo "Purge: mariadb-client:amd64 (1:10.11.6-0+deb12u1), mariadb-client-core:amd64 (1:10.11.6-0+deb12u1)"
    echo "End-Date: $(date -d '9 days ago 11:04:15' '+%Y-%m-%d  %H:%M:%S')"
  } >>/var/log/apt/history.log
  cron
else
  CRONLOG=/var/log/cron; TAG=CROND
  echo "$(date -d '9 days ago 11:04:12' '+%Y-%m-%dT%H:%M:%S%z') SUBDEBUG Erase: mariadb-3:10.5.27-1.el9_5.x86_64" >>/var/log/dnf.rpm.log
  crond
fi
cat >/usr/local/bin/db-backup.sh <<'S'
#!/bin/sh
# nightly database backup
DEST=/var/backups/db
mysqldump --single-transaction --all-databases | gzip >"$DEST/all-$(date +%F).sql.gz"
find "$DEST" -name 'all-*.sql.gz' -mtime +30 -delete
S
chmod 755 /usr/local/bin/db-backup.sh
printf '# nightly DB backup\n30 2 * * * root /usr/local/bin/db-backup.sh >/dev/null 2>&1\n' >/etc/cron.d/db-backup
mkdir -p /var/backups/db
for n in $(seq 14 -1 1); do
  f=/var/backups/db/all-$(date -d "$n days ago" +%F).sql.gz
  if [ "$n" -ge 10 ]; then head -c 4194304 /dev/urandom >"$f"; else : | gzip >"$f"; fi
  touch -d "$n days ago 02:30:04" "$f"
  echo "$(ts "$n days ago 02:30:01") $H $TAG[$((3000 + n))]: (root) CMD (/usr/local/bin/db-backup.sh >/dev/null 2>&1)" >>"$CRONLOG"
done
touch /tmp/onduty-ready
exec sleep infinity
