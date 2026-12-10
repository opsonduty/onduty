#!/bin/sh
# A healthy web + database box whose logs still hold errors from an incident
# three weeks ago: MySQL refusing connections, a clock step, a permissions
# mistake, DNS failures, a "not yet valid" certificate. All long fixed; the
# lines are dated, so onduty must report nothing.
for b in /usr/sbin/mariadbd /usr/libexec/mariadbd /usr/sbin/mysqld /usr/libexec/mysqld; do
  [ -x "$b" ] && BIN=$b && break
done
[ -d /var/lib/mysql/mysql ] || { mariadb-install-db --user=mysql || mysql_install_db --user=mysql; } >/dev/null 2>&1
mkdir -p /run/mysqld /run/mariadb /var/log/mariadb /var/log/mysql /var/log/shop /var/log/nginx
chown mysql:mysql /run/mysqld /run/mariadb /var/log/mariadb /var/log/mysql
"$BIN" --user=mysql >/dev/null 2>&1 &
for _ in $(seq 1 60); do mysqladmin ping >/dev/null 2>&1 && break; sleep 1; done

iso() { date -d "$1" '+%Y-%m-%dT%H:%M:%S'; }
old="21 days ago"
cat >> /var/log/shop/app.log <<LOG
$(iso "$old") shop[311]: ERROR db connect failed: ERROR 1040 (HY000): Too many connections
$(iso "$old") shop[311]: ERROR db connect failed: ERROR 1040 (HY000): Too many connections
$(iso "$old") shop[311]: ERROR payment API: x509: certificate has expired or is not yet valid
$(iso "$old") shop[311]: ERROR fetch rates: curl: (6) Could not resolve host: api.rates.example
$(iso "$old") shop[311]: ERROR fetch rates: Temporary failure in name resolution
$(iso "now") shop[311]: INFO request ok path=/cart status=200 ms=18
LOG
echo "$(date -d "$old" '+%b %e %H:%M:%S') web1 chronyd[612]: System clock wrong by 3600.418 seconds, adjustment started" >> /var/log/messages
echo "$(date -d "$old" '+%b %e %H:%M:%S') web1 chronyd[612]: Can't synchronise: no selectable sources" >> /var/log/messages
echo "$(date -d "$old" '+%Y/%m/%d %H:%M:%S') [crit] 812#812: *41 open() \"/var/www/shop/index.html\" failed (13: Permission denied), client: 127.0.0.1, server: shop.example.test, request: \"GET / HTTP/1.1\"" >> /var/log/nginx/error.log
nginx
touch /tmp/onduty-ready
exec sleep infinity
