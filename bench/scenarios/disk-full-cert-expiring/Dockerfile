ARG BASE=debian:12
FROM ${BASE}
RUN if command -v apt-get >/dev/null; then \
      apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends nginx openssl \
      && rm -rf /var/lib/apt/lists/*; \
    else pm=$(command -v dnf || command -v yum); $pm install -y nginx openssl && $pm clean all; fi
RUN printf 'server {\n  listen 8443 ssl;\n  server_name api.example.test;\n  ssl_certificate /etc/ssl/api/fullchain.pem;\n  ssl_certificate_key /etc/ssl/api/privkey.pem;\n  root /srv/uploads;\n}\n' \
      > /etc/nginx/conf.d/api.conf \
 && printf 'server {\n  listen 9443 ssl;\n  server_name www.example.test;\n  ssl_certificate /etc/ssl/www/fullchain.pem;\n  ssl_certificate_key /etc/ssl/www/privkey.pem;\n  root /usr/share/nginx/html;\n}\n' \
      > /etc/nginx/conf.d/www.conf
COPY setup.sh /setup.sh
RUN chmod +x /setup.sh
CMD ["/setup.sh"]
