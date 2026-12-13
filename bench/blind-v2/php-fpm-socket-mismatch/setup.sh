#!/bin/sh
# After the OS upgrade PHP moved to a new version: php-fpm runs and listens
# on its new socket, nginx runs, but the shop vhost still passes PHP to the
# old version's socket, which no longer exists. Every .php request is a 502.
if [ -f /etc/debian_version ]; then
  FPM=$(ls /usr/sbin/php-fpm* | head -1)
  OLD=/run/php/php7.4-fpm.sock
  mkdir -p /run/php
  rm -f /etc/nginx/sites-enabled/default
else
  FPM=/usr/sbin/php-fpm
  OLD=/var/opt/remi/php74/run/php-fpm/www.sock
  mkdir -p /run/php-fpm
fi
mkdir -p /var/www/shop
cat >/var/www/shop/index.php <<'P'
<?php echo "<h1>Shop</h1>"; ?>
P
echo '<h1>Static OK</h1>' >/var/www/shop/robots.txt
cat >/etc/nginx/conf.d/shop.conf <<C
server {
    listen 80;
    server_name shop.example.com www.shop.example.com;
    root /var/www/shop;
    index index.php;
    location / { try_files \$uri \$uri/ /index.php?\$args; }
    location ~ \.php\$ {
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME \$document_root\$fastcgi_script_name;
        fastcgi_pass unix:$OLD;
    }
}
C
"$FPM" -D
nginx
sleep 1
for _ in $(seq 1 10); do
  for p in / /index.php /product/blue-mug /cart /robots.txt; do
    curl -s -o /dev/null -H 'Host: shop.example.com' -A 'Mozilla/5.0 (Windows NT 10.0; Win64; x64)' "http://127.0.0.1$p"
  done
done
echo ONDUTY-READY
exec sleep infinity
