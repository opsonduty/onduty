#!/bin/sh
# The shop was rebranded from oldshop.example to shop.example.com. The new
# vhost was made by copying the old one: server_name changed, but
# ssl_certificate still points at the old domain's certificate (valid for
# another 2 months, so nothing expires). Every browser on
# https://shop.example.com gets a name-mismatch warning.
W=/tmp/ca
mkdir -p $W/newcerts && : >$W/index.txt && echo 2000 >$W/serial
cat >$W/ca.cnf <<C
[ca]
default_ca = CA_default
[CA_default]
dir = $W
database = $W/index.txt
new_certs_dir = $W/newcerts
serial = $W/serial
default_md = sha256
policy = policy_any
copy_extensions = copy
[policy_any]
commonName = supplied
C
openssl req -x509 -newkey rsa:2048 -nodes -keyout $W/ca.key -out $W/ca.pem -days 3650 \
  -subj "/O=Bench Test CA/CN=Bench Test R10" 2>/dev/null
issue() { # domain, days ago issued, days left
  openssl req -new -newkey rsa:2048 -nodes -keyout $W/$1.key -out $W/$1.csr \
    -subj "/CN=$1" -addext "subjectAltName=DNS:$1,DNS:www.$1" 2>/dev/null
  openssl ca -batch -notext -config $W/ca.cnf -cert $W/ca.pem -keyfile $W/ca.key -in $W/$1.csr -out $W/$1.crt \
    -startdate "$(date -u -d "-$2 days" +%Y%m%d%H%M%SZ)" -enddate "$(date -u -d "+$3 days" +%Y%m%d%H%M%SZ)" 2>/dev/null
}
issue oldshop.example 30 60
cp $W/ca.pem /etc/pki/ca-trust/source/anchors/bench-ca.pem 2>/dev/null && update-ca-trust 2>/dev/null
cp $W/ca.pem /usr/local/share/ca-certificates/bench-ca.crt 2>/dev/null && update-ca-certificates >/dev/null 2>&1

if [ -f /etc/debian_version ]; then S=/etc/ssl/certs K=/etc/ssl/private; else S=/etc/pki/tls/certs K=/etc/pki/tls/private; fi
mkdir -p $S $K /var/www/shop
cat $W/oldshop.example.crt $W/ca.pem >$S/oldshop.example.fullchain.pem
cp $W/oldshop.example.key $K/oldshop.example.key && chmod 600 $K/oldshop.example.key
echo '<h1>Shop</h1>' >/var/www/shop/index.html
[ -f /etc/debian_version ] && rm -f /etc/nginx/sites-enabled/default
cat >/etc/nginx/conf.d/shop.example.com.conf <<C
# copied from oldshop.example.conf on 2026-11-28
server {
    listen 80;
    server_name shop.example.com www.shop.example.com;
    return 301 https://\$host\$request_uri;
}
server {
    listen 443 ssl;
    server_name shop.example.com www.shop.example.com;
    root /var/www/shop;
    ssl_certificate     $S/oldshop.example.fullchain.pem;
    ssl_certificate_key $K/oldshop.example.key;
}
C
nginx
sleep 1
# the uptime monitor's local probe (cron, every 5 minutes)
mkdir -p /var/log/uptime
for _ in 1 2 3; do
  out=$(curl -sS -o /dev/null --resolve shop.example.com:443:127.0.0.1 https://shop.example.com/ 2>&1)
  echo "$(date '+%F %T') https://shop.example.com/ DOWN: $out" >>/var/log/uptime/probe.log
done
echo ONDUTY-READY
exec sleep infinity
