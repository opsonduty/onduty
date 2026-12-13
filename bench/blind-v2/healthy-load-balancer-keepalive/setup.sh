#!/bin/sh
# HEALTHY. This web server sits behind the hosting provider's two load
# balancers (10.20.0.5, 10.20.0.6; on lo here, docker.flags NET_ADMIN). All
# traffic arrives from those two addresses: each holds ~80 keep-alive
# connections and opens a health-check connection every 2 seconds, so ss
# shows ~160 established connections from two IPs and a pile of TIME_WAIT.
# That is how a load-balanced backend looks, not a flood: the real visitors
# are in X-Forwarded-For (nginx realip), the site answers fast.
ip addr add 10.20.0.5/32 dev lo
ip addr add 10.20.0.6/32 dev lo
[ -f /etc/debian_version ] && rm -f /etc/nginx/sites-enabled/default
mkdir -p /var/www/shop/static /var/www/shop/products
echo '<h1>Shop</h1>' >/var/www/shop/index.html
for p in products/index.html products/blue-mug cart about static/site.css static/logo.png; do echo ok >/var/www/shop/$p; done
cat >/etc/nginx/conf.d/shop.conf <<'C'
# behind the provider's load balancers
set_real_ip_from 10.20.0.5;
set_real_ip_from 10.20.0.6;
real_ip_header X-Forwarded-For;
log_format lb '$remote_addr via $realip_remote_addr - [$time_local] "$request" $status $body_bytes_sent "$http_user_agent" rt=$request_time';
server {
    listen 80;
    server_name shop.example.com;
    root /var/www/shop;
    index index.html;
    keepalive_timeout 300s;
    keepalive_requests 10000;
    access_log /var/log/nginx/shop.access.log lb;
    location = /healthz { access_log off; default_type text/plain; return 200 "ok\n"; }
}
C
nginx
sleep 1
nohup python3 /usr/local/lib/lb-pool.py >/dev/null 2>&1 &
sleep 15
echo ONDUTY-READY
exec sleep infinity
