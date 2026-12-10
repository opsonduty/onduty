#!/bin/sh
# The shop app leaks DB connections (persistent connections never closed):
# max_connections is reached and every new connection gets error 1040.
if [ -f /etc/debian_version ]; then
  LOG=/var/log/mysql/error.log; CNF=/etc/mysql/mariadb.conf.d/60-shop.cnf
else
  LOG=/var/log/mariadb/mariadb.log; CNF=/etc/my.cnf.d/60-shop.cnf
fi
mkdir -p "$(dirname "$LOG")" /run/mysqld
chown mysql:mysql "$(dirname "$LOG")" /run/mysqld
printf '[mysqld]\nmax_connections = 30\nlog_error = %s\n' "$LOG" >"$CNF"
if [ ! -d /var/lib/mysql/mysql ]; then
  "$(command -v mariadb-install-db || command -v mysql_install_db)" --user=mysql --datadir=/var/lib/mysql >/dev/null 2>&1
fi
MYSQL=$(command -v mariadb || command -v mysql)
ADMIN=$(command -v mariadb-admin || command -v mysqladmin)
"$(command -v mariadbd-safe || command -v mysqld_safe)" >/dev/null 2>&1 &
for _ in $(seq 1 40); do "$ADMIN" ping >/dev/null 2>&1 && break; sleep 1; done
"$MYSQL" -e "CREATE DATABASE shop; CREATE USER 'shop'@'localhost' IDENTIFIED BY 'Sh0p-db-pass'; GRANT ALL ON shop.* TO 'shop'@'localhost';"
# 30 leaked, idle connections from the app user
for _ in $(seq 1 30); do sleep infinity | "$MYSQL" -ushop -pSh0p-db-pass shop & done
sleep 3
mkdir -p /var/log/shop
for _ in 1 2 3 4 5; do
  out=$("$MYSQL" -ushop -pSh0p-db-pass shop -e 'SELECT 1' 2>&1)
  echo "$(date -u '+%Y-%m-%dT%H:%M:%SZ') ERROR database connection failed: $out" >>/var/log/shop/app.log
  sleep 1
done
touch /tmp/onduty-ready
exec sleep infinity
