#!/bin/sh
# HEALTHY. The site moved from Apache to nginx three weeks ago. Apache is
# still installed (other packages depend on it) but deliberately disabled;
# nginx is enabled, owns port 80 and serves the site. Apache's error log
# still holds the errors from the day of the switch, when both tried to start
# at boot ("Address already in use", "no listening sockets available") and
# apache was then disabled. Nothing needs action.
if [ -f /etc/debian_version ]; then
  A=apache2 ALOG=/var/log/apache2/error.log
  rm -f /etc/nginx/sites-enabled/default
else
  A=httpd ALOG=/var/log/httpd/error_log
fi
systemctl disable $A >/dev/null 2>&1
rm -f /etc/systemd/system/multi-user.target.wants/$A.service
[ -x /usr/sbin/update-rc.d ] && update-rc.d $A disable >/dev/null 2>&1
systemctl enable nginx >/dev/null 2>&1

mkdir -p "$(dirname $ALOG)"
d() { date -d "$(date -d "-$1 days" +%F) $2" '+%a %b %d %H:%M:%S.%6N %Y'; }
{
  echo "[$(d 40 03:10:02)] [mpm_event:notice] [pid 702:tid 702] AH00489: Apache/2.4 configured -- resuming normal operations"
  echo "[$(d 40 03:10:02)] [core:notice] [pid 702:tid 702] AH00094: Command line: '/usr/sbin/$A'"
  echo "[$(d 21 02:14:51)] [mpm_event:notice] [pid 702:tid 702] AH00491: caught SIGTERM, shutting down"
  echo "[$(d 21 02:16:09)] [core:error] [pid 811:tid 811] (98)Address already in use: AH00072: make_sock: could not bind to address [::]:80"
  echo "[$(d 21 02:16:09)] [core:error] [pid 811:tid 811] (98)Address already in use: AH00072: make_sock: could not bind to address 0.0.0.0:80"
  echo "[$(d 21 02:16:09)] [mpm_event:alert] [pid 811:tid 811] no listening sockets available, shutting down"
  echo "[$(d 21 02:16:09)] [:emerg] [pid 811:tid 811] AH00015: Unable to open logs"
} >$ALOG
touch -d "$(date -d '-21 days' +%F) 02:16:09" $ALOG

mkdir -p /var/www/shop
echo '<h1>Shop</h1>' >/var/www/shop/index.html
cat >/etc/nginx/conf.d/shop.conf <<'C'
# migrated from the apache vhost on 2026-11-22
server {
    listen 80;
    server_name shop.example.com www.shop.example.com;
    root /var/www/shop;
}
C
nginx
sleep 1
for _ in $(seq 1 20); do
  curl -s -o /dev/null -H 'Host: shop.example.com' -A 'Mozilla/5.0 (X11; Linux x86_64) Firefox/128.0' http://127.0.0.1/
done
echo ONDUTY-READY
exec sleep infinity
