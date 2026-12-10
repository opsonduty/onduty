#!/bin/sh
# Installing PHP pulled in Apache, which started first and took port 80.
# nginx now fails at startup: bind() to 0.0.0.0:80 failed (98).
if [ -f /etc/debian_version ]; then
  apache2ctl start >/dev/null 2>&1
  mkdir -p /var/log/apt
  {
    echo ""
    echo "Start-Date: $(date -d '-2 hours' '+%Y-%m-%d  %H:%M:%S')"
    echo "Commandline: apt-get install -y php"
    echo "Install: php8.2:amd64 (8.2.26-1~deb12u1), libapache2-mod-php8.2:amd64 (8.2.26-1~deb12u1, automatic), apache2:amd64 (2.4.62-1~deb12u2, automatic), apache2-bin:amd64 (2.4.62-1~deb12u2, automatic)"
    echo "End-Date: $(date -d '-2 hours' '+%Y-%m-%d  %H:%M:%S')"
  } >>/var/log/apt/history.log
else
  httpd -k start >/dev/null 2>&1
  echo "$(date -d '-2 hours' '+%Y-%m-%dT%H:%M:%S%z') SUBDEBUG Installed: httpd-2.4.62-1.el9.x86_64" >>/var/log/dnf.rpm.log
  echo "$(date -d '-2 hours' '+%Y-%m-%dT%H:%M:%S%z') SUBDEBUG Installed: php-8.0.30-1.el9.x86_64" >>/var/log/dnf.rpm.log
fi
sleep 1
cat >/etc/nginx/conf.d/shop.conf <<'C'
server {
    listen 80;
    server_name shop.example.com;
    root /var/www/shop;
}
C
mkdir -p /var/www/shop
nginx >/dev/null 2>&1   # fails: address already in use
touch /tmp/onduty-ready
exec sleep infinity
