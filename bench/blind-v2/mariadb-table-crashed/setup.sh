#!/bin/sh
# A WordPress shop on a server migrated years ago: wp_options is still MyISAM
# and automatic MyISAM recovery is switched off in the old my.cnf. After a
# hard reset the index file of wp_options is corrupt; MariaDB is up and every
# other table works, but every page load fails on wp_options
# ("Index for table ... is corrupt; try to repair it", error 126).
if [ -f /etc/debian_version ]; then
  CNF=/etc/mysql/mariadb.conf.d/60-shop.cnf LOGDIR=/var/log/mysql LOG=/var/log/mysql/error.log
else
  CNF=/etc/my.cnf.d/60-shop.cnf LOGDIR=/var/log/mariadb LOG=/var/log/mariadb/mariadb.log
fi
mkdir -p "$LOGDIR" /run/mysqld && chown mysql:mysql "$LOGDIR" /run/mysqld
cat >"$CNF" <<C
# carried over from the old server (MySQL 5.5 era tuning)
[mysqld]
log_error = $LOG
myisam_recover_options = OFF
key_buffer_size = 32M
innodb_buffer_pool_size = 64M
max_connections = 60
performance_schema = OFF
C
[ -d /var/lib/mysql/mysql ] || mysql_install_db --user=mysql --datadir=/var/lib/mysql >/dev/null 2>&1
MYSQLD=$(command -v mariadbd || command -v mysqld || ls /usr/libexec/mariadbd /usr/libexec/mysqld /usr/sbin/mariadbd /usr/sbin/mysqld 2>/dev/null | head -1)
start() {
  "$MYSQLD" --user=mysql >/dev/null 2>&1 &
  for _ in $(seq 1 60); do mysqladmin ping >/dev/null 2>&1 && return; sleep 1; done
}
start
mysql <<'SQL'
CREATE DATABASE wordpress;
CREATE USER 'wp_shop'@'localhost' IDENTIFIED BY 'Xq7-shop-db-2019';
GRANT ALL ON wordpress.* TO 'wp_shop'@'localhost';
USE wordpress;
CREATE TABLE wp_options (
  option_id bigint unsigned NOT NULL AUTO_INCREMENT,
  option_name varchar(191) NOT NULL DEFAULT '',
  option_value longtext NOT NULL,
  autoload varchar(20) NOT NULL DEFAULT 'yes',
  PRIMARY KEY (option_id),
  UNIQUE KEY option_name (option_name),
  KEY autoload (autoload)
) ENGINE=MyISAM DEFAULT CHARSET=utf8mb4;
CREATE TABLE wp_posts (ID bigint unsigned NOT NULL AUTO_INCREMENT PRIMARY KEY,
  post_title text NOT NULL, post_status varchar(20) NOT NULL DEFAULT 'publish') ENGINE=InnoDB;
INSERT INTO wp_options (option_name, option_value) VALUES
  ('siteurl','https://shop.example.com'),('home','https://shop.example.com'),
  ('blogname','Example Shop'),('template','storefront'),('stylesheet','storefront');
INSERT INTO wp_posts (post_title) VALUES ('Hello world'),('Shipping'),('Returns');
SQL
i=0
while [ $i -lt 600 ]; do
  echo "INSERT INTO wp_options (option_name, option_value, autoload) VALUES ('_transient_wc_cache_$i', REPEAT('x', 300), 'no');"
  i=$((i + 1))
done | mysql wordpress
mysqladmin shutdown
sleep 2

# the hard reset: index blocks of wp_options.MYI overwritten
MYI=/var/lib/mysql/wordpress/wp_options.MYI
dd if=/dev/urandom of="$MYI" bs=1024 seek=1 count=24 conv=notrunc 2>/dev/null

start
# the site's PHP requests since the reboot
{
for _ in $(seq 1 12); do
  ts=$(date -u '+%d-%b-%Y %H:%M:%S UTC')
  err=$(mysql -uwp_shop -pXq7-shop-db-2019 wordpress -N -e "SELECT option_value FROM wp_options WHERE autoload = 'yes'" 2>&1 >/dev/null | grep '^ERROR' | sed 's/^ERROR [0-9]* ([^)]*) at line [0-9]*: //')
  [ -n "$err" ] && echo "[$ts] WordPress database error $err for query SELECT option_name, option_value FROM wp_options WHERE autoload = 'yes' made by require('wp-blog-header.php'), wp_load_alloptions"
  err=$(mysql -uwp_shop -pXq7-shop-db-2019 wordpress -N -e "SELECT option_value FROM wp_options WHERE option_name = 'siteurl'" 2>&1 >/dev/null | grep '^ERROR' | sed 's/^ERROR [0-9]* ([^)]*) at line [0-9]*: //')
  [ -n "$err" ] && echo "[$ts] WordPress database error $err for query SELECT option_value FROM wp_options WHERE option_name = 'siteurl' LIMIT 1 made by require('wp-load.php'), get_option"
  mysql -uwp_shop -pXq7-shop-db-2019 wordpress -N -e "SELECT COUNT(*) FROM wp_posts" >/dev/null 2>&1
done
} >/var/log/php-wp-errors.log
mkdir -p /var/www/shop/wp-content && cp /var/log/php-wp-errors.log /var/www/shop/wp-content/debug.log
echo ONDUTY-READY
exec sleep infinity
