#!/bin/sh
# checkout.php calls the payment provider with no timeout and blocks for
# minutes. With pm.max_children = 4 every PHP-FPM worker is stuck there:
# the whole site queues, nginx returns 504s.
if [ -f /etc/debian_version ]; then
  WEBUSER=www-data; POOL=$(ls -d /etc/php/*/fpm/pool.d)/www.conf; mkdir -p /run/php
else
  WEBUSER=nginx; POOL=/etc/php-fpm.d/www.conf; mkdir -p /run/php-fpm
fi
mkdir -p /var/log/php-fpm /var/www/shop
cat >"$POOL" <<C
[www]
user = $WEBUSER
group = $WEBUSER
listen = 127.0.0.1:9000
pm = dynamic
pm.max_children = 4
pm.start_servers = 2
pm.min_spare_servers = 1
pm.max_spare_servers = 3
request_slowlog_timeout = 5s
slowlog = /var/log/php-fpm/www-slow.log
C
printf '<?php\n// talks to the payment provider: no connect/read timeout set\nsleep(300);\necho "ok";\n' >/var/www/shop/checkout.php
printf '<?php echo "shop home";\n' >/var/www/shop/index.php
cat >/etc/nginx/conf.d/shop.conf <<'C'
server {
    listen 80;
    server_name shop.example.com;
    root /var/www/shop;
    index index.php;
    location ~ \.php$ {
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
        fastcgi_pass 127.0.0.1:9000;
        fastcgi_read_timeout 10s;
    }
}
C
# -D: EL7's php-fpm.conf says daemonize = no (for systemd), which would
# block here.
"$(ls /usr/sbin/php-fpm* | head -1)" -D
nginx
sleep 1
(
  while :; do
    for _ in 1 2 3 4 5 6; do
      curl -s -o /dev/null -m 15 -H 'Host: shop.example.com' http://127.0.0.1/checkout.php &
    done
    curl -s -o /dev/null -m 15 -H 'Host: shop.example.com' http://127.0.0.1/ &
    sleep 4
  done
) &
sleep 25
echo ONDUTY-READY
exec sleep infinity
