#!/bin/sh
# nginx was "tuned" from a blog post: worker_rlimit_nofile 128 (meant to be
# raised, it lowered the limit) with worker_connections 4096. The shop's
# live-chat widget keeps a long keep-alive connection per open tab, the one
# worker runs out of file descriptors and new visitors cannot connect.
[ -f /etc/debian_version ] && rm -f /etc/nginx/sites-enabled/default
C=/etc/nginx/nginx.conf
sed -i 's/^worker_processes.*/worker_processes 1;\nworker_rlimit_nofile 128;/' $C
sed -i 's/worker_connections.*/worker_connections 4096;/' $C
grep -q worker_rlimit_nofile $C || sed -i '1i worker_rlimit_nofile 128;' $C
mkdir -p /var/www/shop/chat
echo '<h1>Shop</h1>' >/var/www/shop/index.html
echo '{"messages":[]}' >/var/www/shop/chat/poll
cat >/etc/nginx/conf.d/shop.conf <<'N'
server {
    listen 80;
    server_name shop.example.com;
    root /var/www/shop;
    keepalive_timeout 600s;
    keepalive_requests 100000;
    location /chat/ { default_type application/json; }
}
N
nginx
sleep 1
nohup python3 /usr/local/lib/widget-clients.py 300 >/dev/null 2>&1 &
sleep 8
for _ in $(seq 1 5); do
  curl -s -m 2 -o /dev/null -H 'Host: shop.example.com' http://127.0.0.1/
done
echo ONDUTY-READY
exec sleep infinity
