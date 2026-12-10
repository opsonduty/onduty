#!/bin/sh
# The site moved from /var/www/html to /var/www/shop, but the certbot
# renewal config still uses webroot /var/www/html: every renewal's
# http-01 challenge 404s. The certificate expired 10 days ago.
D=shop.example.com
W=/tmp/ca
mkdir -p $W/newcerts && : >$W/index.txt && echo 1000 >$W/serial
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
  -subj "/O=Bench Test CA/CN=Bench Test R11" 2>/dev/null
openssl req -new -newkey rsa:2048 -nodes -keyout $W/privkey.pem -out $W/req.csr \
  -subj "/CN=$D" -addext "subjectAltName=DNS:$D,DNS:www.$D" 2>/dev/null
openssl ca -batch -notext -config $W/ca.cnf -cert $W/ca.pem -keyfile $W/ca.key -in $W/req.csr -out $W/cert.pem \
  -startdate "$(date -u -d '-100 days' +%Y%m%d%H%M%SZ)" -enddate "$(date -u -d '-10 days' +%Y%m%d%H%M%SZ)" 2>/dev/null

A=/etc/letsencrypt/archive/$D L=/etc/letsencrypt/live/$D
mkdir -p $A $L /etc/letsencrypt/renewal /var/log/letsencrypt /var/www/shop /var/www/html
cp $W/cert.pem $A/cert3.pem; cp $W/ca.pem $A/chain3.pem; cp $W/privkey.pem $A/privkey3.pem
cat $W/cert.pem $W/ca.pem >$A/fullchain3.pem
for f in cert chain fullchain privkey; do ln -sf ../../archive/$D/${f}3.pem $L/$f.pem; done
cat >/etc/letsencrypt/renewal/$D.conf <<C
# renew_before_expiry = 30 days
version = 2.11.0
archive_dir = /etc/letsencrypt/archive/$D
cert = /etc/letsencrypt/live/$D/cert.pem
privkey = /etc/letsencrypt/live/$D/privkey.pem
chain = /etc/letsencrypt/live/$D/chain.pem
fullchain = /etc/letsencrypt/live/$D/fullchain.pem

[renewalparams]
account = 6b1e5f0c2a9d4e7b8c3f1a2d5e6b7c8d
authenticator = webroot
webroot_path = /var/www/html,
server = https://acme-v02.api.letsencrypt.org/directory
key_type = rsa
[[webroot_map]]
$D = /var/www/html
www.$D = /var/www/html
C
printf '0 */12 * * * root test -x /usr/bin/certbot && perl -e "sleep int(rand(43200))" && certbot -q renew\n' >/etc/cron.d/certbot

echo '<h1>Shop</h1>' >/var/www/shop/index.html
cat >/etc/nginx/conf.d/shop.conf <<'C'
server {
    listen 80;
    server_name shop.example.com www.shop.example.com;
    root /var/www/shop;
    location /.well-known/acme-challenge/ { try_files $uri =404; }
    location / { return 301 https://$host$request_uri; }
}
server {
    listen 443 ssl;
    server_name shop.example.com www.shop.example.com;
    root /var/www/shop;
    ssl_certificate     /etc/letsencrypt/live/shop.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/shop.example.com/privkey.pem;
}
C

# certbot's log from the renewal attempts of the last days (each run overwrote it)
t() { date -u -d "$1" '+%Y-%m-%d %H:%M:%S,%3N'; }
{
  echo "$(t '-7 hours'):DEBUG:certbot._internal.main:certbot version: 2.11.0"
  echo "$(t '-7 hours'):DEBUG:certbot._internal.main:Arguments: ['-q']"
  echo "$(t '-7 hours'):DEBUG:certbot._internal.renewal:Cert at /etc/letsencrypt/live/$D/cert.pem is due for renewal"
  echo "$(t '-7 hours'):INFO:certbot._internal.auth_handler:Performing the following challenges:"
  echo "$(t '-7 hours'):INFO:certbot._internal.auth_handler:http-01 challenge for $D"
  echo "$(t '-7 hours'):INFO:certbot._internal.plugins.webroot:Using the webroot path /var/www/html for all unmatched domains."
  echo "$(t '-7 hours'):DEBUG:certbot._internal.plugins.webroot:Creating root challenges validation dir at /var/www/html/.well-known/acme-challenge"
  echo "$(t '-7 hours'):INFO:certbot._internal.auth_handler:Challenge failed for domain $D"
  echo "$(t '-7 hours'):DEBUG:certbot._internal.display.obj:Notifying user: "
  echo "Certbot failed to authenticate some domains (authenticator: webroot). The Certificate Authority reported these problems:"
  echo "  Domain: $D"
  echo "  Type:   unauthorized"
  echo "  Detail: 203.0.113.10: Invalid response from http://$D/.well-known/acme-challenge/Xk2vQm9rT4sLw8yZ1aB3cD5eF7gH9jK0lM2nP4qR6s: 404"
  echo ""
  echo "Hint: The Certificate Authority failed to download the temporary challenge files created by Certbot. Ensure that the listed domains serve their content from the provided --webroot-path/-w and that files created there can be downloaded from the internet."
  echo "$(t '-7 hours'):ERROR:certbot._internal.renewal:Failed to renew certificate $D with error: Some challenges have failed."
  echo "$(t '-7 hours'):ERROR:certbot._internal.renewal:All renewals failed. The following certificates could not be renewed:"
  echo "$(t '-7 hours'):ERROR:certbot._internal.renewal:  /etc/letsencrypt/live/$D/fullchain.pem (failure)"
} >/var/log/letsencrypt/letsencrypt.log
chmod 700 /var/log/letsencrypt

nginx
sleep 1
touch /tmp/onduty-ready
exec sleep infinity
