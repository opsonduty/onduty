#!/bin/sh
# MariaDB with max_connections = 10. Ten app connections hang on a slow
# query (SLEEP stands in for a locked table), so the next client is refused
# with ERROR 1040 and the app logs it.
for b in /usr/sbin/mariadbd /usr/libexec/mariadbd /usr/sbin/mysqld /usr/libexec/mysqld; do
  [ -x "$b" ] && BIN=$b && break
done
[ -d /var/lib/mysql/mysql ] || { mariadb-install-db --user=mysql || mysql_install_db --user=mysql; } >/dev/null 2>&1
mkdir -p /run/mysqld /run/mariadb /var/log/mariadb /var/log/mysql
chown mysql:mysql /run/mysqld /run/mariadb /var/log/mariadb /var/log/mysql
"$BIN" --user=mysql >/dev/null 2>&1 &
for _ in $(seq 1 60); do mysqladmin ping >/dev/null 2>&1 && break; sleep 1; done
mysql -e "CREATE USER 'shop'@'127.0.0.1' IDENTIFIED BY 'shop-pw'; GRANT SELECT ON *.* TO 'shop'@'127.0.0.1';"

for _ in $(seq 1 10); do
  mysql -h127.0.0.1 -ushop -pshop-pw -e 'SELECT SLEEP(86400)' >/dev/null 2>&1 &
done
sleep 3
for _ in 1 2; do
  mysql -h127.0.0.1 -ushop -pshop-pw -e 'SELECT 1' 2>&1 | while read -r l; do
    echo "$(date -Is) shop-worker[311]: db connect failed: $l" >> /var/log/shop-worker.log
  done
done
echo "$(date -Is) shop-worker[311]: INFO retrying in 5s" >> /var/log/shop-worker.log
touch /tmp/onduty-ready
exec sleep infinity
