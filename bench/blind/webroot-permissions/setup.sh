#!/bin/sh
# A deploy ran as root with umask 077 (rsync -a from a 0700 build dir):
# /var/www/shop is now 0700 root:root and nginx workers get 403 on everything.
[ -f /etc/debian_version ] && WEBUSER=www-data || WEBUSER=nginx
mkdir -p /var/www/shop/assets
echo '<h1>Shop</h1>' >/var/www/shop/index.html
echo 'body{}' >/var/www/shop/assets/site.css
chown -R root:root /var/www/shop
chmod 700 /var/www/shop /var/www/shop/assets
chmod 600 /var/www/shop/index.html /var/www/shop/assets/site.css
cat >/etc/nginx/conf.d/shop.conf <<'C'
server {
    listen 80;
    server_name shop.example.com;
    root /var/www/shop;
    index index.html;
}
C
nginx
sleep 1
for _ in $(seq 1 15); do
  for p in / /assets/site.css /index.html; do
    curl -s -o /dev/null -H 'Host: shop.example.com' "http://127.0.0.1$p"
  done
done
touch /tmp/onduty-ready
exec sleep infinity
