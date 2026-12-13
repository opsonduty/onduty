#!/bin/sh
# Ticket: "we can't upload product photos any more, the upload just fails".
# The shop moved behind nginx last week; PHP's upload_max_filesize was raised
# to 64M, but nginx still has its default client_max_body_size (1m), so
# every upload over 1 MB is rejected with 413 before PHP sees it. Small
# uploads and the rest of the site work.
[ -f /etc/debian_version ] && rm -f /etc/nginx/sites-enabled/default
mkdir -p /var/www/shop/wp-admin
echo '<h1>Shop</h1>' >/var/www/shop/index.html
cat >/etc/nginx/conf.d/shop.conf <<'C'
server {
    listen 80;
    server_name shop.example.com;
    root /var/www/shop;
    index index.html;
    # stand-in for the PHP backend: the upload handler answers small uploads
    location = /wp-admin/async-upload.php {
        default_type application/json;
        return 200 '{"success":true}';
    }
}
C
nginx
sleep 1
head -c 300000 /dev/urandom >/tmp/thumb.jpg
for sz in 4 6 3 9 5 12 4 7; do
  head -c $((sz * 1024 * 1024)) /dev/urandom >/tmp/photo.jpg
  curl -s -o /dev/null -H 'Host: shop.example.com' -A 'Mozilla/5.0 (Macintosh; Intel Mac OS X 14_5) Safari/605.1.15' \
    -F "async-upload=@/tmp/photo.jpg;type=image/jpeg" -F name=IMG_20261212.jpg \
    http://127.0.0.1/wp-admin/async-upload.php
  curl -s -o /dev/null -H 'Host: shop.example.com' -F "async-upload=@/tmp/thumb.jpg;type=image/jpeg" \
    http://127.0.0.1/wp-admin/async-upload.php
  curl -s -o /dev/null -H 'Host: shop.example.com' http://127.0.0.1/
done
rm -f /tmp/photo.jpg /tmp/thumb.jpg
echo ONDUTY-READY
exec sleep infinity
