#!/bin/sh
# nginx serves a certificate that expires in 3 days (renewal never ran).
# Generated at start so "3 days" is relative to now.
mkdir -p /etc/ssl/shop
openssl req -x509 -newkey rsa:2048 -nodes -days 3 \
  -subj "/CN=shop.example.test" \
  -keyout /etc/ssl/shop/privkey.pem -out /etc/ssl/shop/fullchain.pem 2>/dev/null
nginx
touch /tmp/onduty-ready
exec sleep infinity
