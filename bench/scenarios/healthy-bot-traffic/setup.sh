#!/bin/sh
# A healthy shop on the open internet: scanners and bots send requests whose
# URL and User-Agent hold error text ("Too many connections", "System clock
# wrong by", "Temporary failure in name resolution"), list directories
# without an index ("directory index ... is forbidden") and probe protected
# files (.env, .git/config: "Permission denied"). Real nginx writes these to
# its logs. Nothing is wrong: onduty must report nothing.
for b in /usr/sbin/mariadbd /usr/libexec/mariadbd /usr/sbin/mysqld /usr/libexec/mysqld; do
  [ -x "$b" ] && BIN=$b && break
done
[ -d /var/lib/mysql/mysql ] || { mariadb-install-db --user=mysql || mysql_install_db --user=mysql; } >/dev/null 2>&1
mkdir -p /run/mysqld /run/mariadb /var/log/mariadb /var/log/mysql
chown mysql:mysql /run/mysqld /run/mariadb /var/log/mariadb /var/log/mysql
"$BIN" --user=mysql >/dev/null 2>&1 &
for _ in $(seq 1 60); do mysqladmin ping >/dev/null 2>&1 && break; sleep 1; done
nginx
sleep 1
get() { curl -s -o /dev/null -H 'Host: shop.example.test' -A "$1" "http://127.0.0.1:8080$2"; }
for _ in 1 2 3; do
  get 'Mozilla/5.0 (compatible; Googlebot/2.1)' /
  get 'Too many connections' /
  get 'System clock wrong by -86400.5 seconds' /cart
  get 'Temporary failure in name resolution' /
  get 'x509: certificate is not yet valid' /
  get 'zgrab/0.x' '/Too%20many%20connections'
  get 'zgrab/0.x' '/System%20clock%20wrong%20by%203600%20seconds'
  get 'Mozilla/5.0' /images/
  get 'Mozilla/5.0' /.env
  get 'Mozilla/5.0' /.git/config
  get 'Mozilla/5.0' /wp-login.php
done
curl -s -o /dev/null -H 'Host: shop.example.test' -e 'http://Too many connections.example/' http://127.0.0.1:8080/
touch /tmp/onduty-ready
exec sleep infinity
