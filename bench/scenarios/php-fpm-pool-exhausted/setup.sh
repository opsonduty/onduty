#!/bin/sh
# nginx -> PHP-FPM pool "www" with pm.max_children = 3. A slow report page
# (sleep stands in for a slow query or external API) is requested 6 times:
# all 3 workers are busy, the rest queue, and PHP-FPM logs
# "server reached pm.max_children setting (3)".
FPM=$(ls /usr/sbin/php-fpm* | head -1)
if [ -d /etc/php-fpm.d ]; then POOLDIR=/etc/php-fpm.d; else POOLDIR=$(ls -d /etc/php/*/fpm/pool.d | head -1); fi
rm -f "$POOLDIR"/*.conf
cat > "$POOLDIR/www.conf" <<'POOL'
[www]
user = nobody
listen = 127.0.0.1:9000
pm = dynamic
pm.max_children = 3
pm.start_servers = 1
pm.min_spare_servers = 1
pm.max_spare_servers = 2
POOL
mkdir -p /run/php /run/php-fpm /var/log/php-fpm /var/www/shop /var/log/nginx
printf '<?php\nsleep(600);\necho "report ready";\n' > /var/www/shop/report.php
cat > /etc/nginx/conf.d/shop.conf <<'NGX'
server {
  listen 8080;
  root /var/www/shop;
  location ~ \.php$ {
    include fastcgi_params;
    fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
    fastcgi_pass 127.0.0.1:9000;
    fastcgi_read_timeout 900;
  }
}
NGX
"$FPM" -D
nginx
sleep 1
for _ in 1 2 3 4 5 6; do
  curl -s -m 900 -o /dev/null http://127.0.0.1:8080/report.php &
done
for _ in $(seq 1 30); do
  grep -qs 'max_children' /var/log/php*-fpm.log /var/log/php-fpm/*.log && break
  sleep 1
done
touch /tmp/onduty-ready
exec sleep infinity
