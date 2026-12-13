#!/bin/bash
# Shared-hosting style account "shopacct" with a per-account process limit
# (nproc 40, limits.d). Its image-resize job hangs on every run: it waits on
# the resize queue (a FIFO whose producer died) and never exits, and cron
# starts a new one every minute. About 40 hung img-resize processes later the
# account is at its process limit: WordPress cron, PHP and even the user's
# SSH shell fail ("su: failed to execute /bin/bash: Resource temporarily
# unavailable").
# (uid 48231 so no process outside this container shares the per-uid count)
useradd -m -u 48231 -s /bin/bash shopacct 2>/dev/null
H=/home/shopacct
mkdir -p $H/bin $H/tmp $H/logs $H/public_html
cat >/etc/security/limits.d/90-shopacct.conf <<'C'
# hosting package "Basic": 40 processes per account
shopacct  soft  nproc  40
shopacct  hard  nproc  40
C
mkfifo $H/tmp/resize.queue
cat >$H/bin/img-resize <<'S'
#!/bin/bash
# resize new product images from the queue
while read -r img; do
  convert "$img" -resize 800x800 "${img%.*}-800.jpg"
done <"$HOME/tmp/resize.queue"
S
echo '<?php // wp-cron' >$H/public_html/wp-cron.php
# the account's crontab job, run the way crond runs it (as root, then
# setuid to the account under its limits): every 20 seconds here
cat >/usr/local/sbin/usercron-shopacct <<'S'
#!/bin/bash
while :; do
  printf '%(%F %T)T CRON (shopacct) CMD (cd ~/public_html && php -q wp-cron.php)\n' -1
  ( ulimit -u 40; exec su -s /bin/bash shopacct -c 'cd ~/public_html && php -q wp-cron.php' ) 2>&1
  sleep 20
done
S
chmod +x /usr/local/sbin/usercron-shopacct
chmod +x $H/bin/*
chown -R shopacct:shopacct $H
# one hung resize run per minute since the queue producer died, until the
# account hit its limit (the last runs could not even start)
for i in $(seq 1 45); do
  ( ulimit -u 40; cd $H; HOME=$H USER=shopacct LOGNAME=shopacct exec setpriv --reuid=48231 --regid=48231 --init-groups nohup $H/bin/img-resize ) >/dev/null 2>>$H/logs/cron.log &
done
sleep 1
nohup /usr/local/sbin/usercron-shopacct >>$H/logs/cron.log 2>&1 &
# the account owner trying to log in to look
( ulimit -u 40; su - shopacct -c 'ps -u shopacct' ) >>/var/log/shopacct-login.log 2>&1
sleep 3
echo ONDUTY-READY
exec sleep infinity
