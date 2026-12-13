ARG BASE=debian:12
FROM ${BASE}
RUN if command -v apt-get >/dev/null; then \
      apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends nginx curl procps \
      && rm -rf /var/lib/apt/lists/*; \
    else pm=$(command -v dnf || command -v yum); $pm install -y nginx procps-ng && $pm clean all; fi
# Everything that needs to exist on the root filesystem is prepared at build
# time: at run time the root filesystem is read-only (docker.flags).
RUN mkdir -p /var/www/shop/wp-content/uploads/2026/12 /var/www/shop/wp-content/cache /var/lib/php/sessions /var/spool/shop \
    && echo '<h1>Shop</h1>' >/var/www/shop/index.html \
    && rm -f /etc/nginx/sites-enabled/default \
    && printf 'server {\n    listen 80;\n    server_name shop.example.com;\n    root /var/www/shop;\n}\n' >/etc/nginx/conf.d/shop.conf \
    && printf 'client_body_temp_path /tmp/nginx/body;\nproxy_temp_path /tmp/nginx/proxy;\nfastcgi_temp_path /tmp/nginx/fastcgi;\nuwsgi_temp_path /tmp/nginx/uwsgi;\nscgi_temp_path /tmp/nginx/scgi;\n' >/etc/nginx/conf.d/00-temp.conf
COPY shop-worker.sh /usr/local/bin/shop-worker
COPY setup.sh /setup.sh
RUN chmod +x /setup.sh /usr/local/bin/shop-worker
CMD ["/setup.sh"]
