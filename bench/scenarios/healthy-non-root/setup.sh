#!/bin/sh
# A healthy box diagnosed by an unprivileged user (run.user: nobody). The
# nightly backup runs from /root (mode 0700), so nobody cannot even stat
# the script or its log; root-only logs are unreadable. Unknown is not
# broken: report nothing, and list what could not be checked.
chmod 700 /root
printf '#!/bin/sh\necho backup ok\n' > /root/backup.sh
chmod 700 /root/backup.sh
echo "backup ok" > /root/backup.log
touch -d "$(date -d 'yesterday' +%F) 02:00" /root/backup.log
echo "0 2 * * * root /root/backup.sh > /root/backup.log 2>&1" >> /etc/crontab
touch -d '60 days ago' /etc/crontab
if command -v cron >/dev/null; then cron; else crond; fi
nginx
touch /tmp/onduty-ready
exec sleep infinity
