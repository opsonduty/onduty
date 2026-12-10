#!/bin/sh
# A deploy extracted the site as the deploy user with a 077 umask: the
# document root is 700 deploy:deploy and nginx's workers cannot enter it.
useradd -m deploy 2>/dev/null
mkdir -p /var/www/shop
echo '<h1>shop</h1>' >/var/www/shop/index.html
chown -R deploy:deploy /var/www/shop
chmod 700 /var/www/shop
chmod 600 /var/www/shop/index.html
cat >/etc/nginx/conf.d/shop.conf <<'C'
server {
    listen 8080;
    server_name shop.example.com;
    root /var/www/shop;
    index index.html;
}
C
nginx
sleep 1
for _ in 1 2 3 4 5; do curl -s -o /dev/null -H 'Host: shop.example.com' http://127.0.0.1:8080/; done
touch /tmp/onduty-ready
exec sleep infinity
