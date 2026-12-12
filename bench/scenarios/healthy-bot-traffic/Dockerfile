ARG BASE=debian:12
FROM ${BASE}
RUN if command -v apt-get >/dev/null; then \
      apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends nginx mariadb-server mariadb-client curl \
      && rm -rf /var/lib/apt/lists/*; \
    else pm=$(command -v dnf || command -v yum); $pm install -y nginx mariadb-server mariadb && $pm clean all; fi
RUN mkdir -p /var/www/shop/images /var/www/shop/.git && echo '<h1>shop</h1>' > /var/www/shop/index.html \
    && echo 'logo' > /var/www/shop/images/logo.png \
    && echo 'DB_PASSWORD=x' > /var/www/shop/.env && echo '[core]' > /var/www/shop/.git/config \
    && chmod 600 /var/www/shop/.env /var/www/shop/.git/config \
    && printf 'server {\n  listen 8080;\n  server_name shop.example.test;\n  root /var/www/shop;\n  index index.html;\n}\n' > /etc/nginx/conf.d/shop.conf
COPY setup.sh /setup.sh
RUN chmod +x /setup.sh
CMD ["/setup.sh"]
