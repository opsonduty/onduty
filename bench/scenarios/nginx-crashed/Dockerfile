ARG BASE=debian:12
FROM ${BASE}
RUN if command -v apt-get >/dev/null; then \
      apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends nginx \
      && rm -rf /var/lib/apt/lists/*; \
    else pm=$(command -v dnf || command -v yum); $pm install -y nginx && $pm clean all; fi
# A typo introduced by a config change: "locaton" instead of "location".
RUN printf 'server {\n  listen 8080;\n  server_name shop.example.test;\n  locaton / {\n    root /var/www/html;\n  }\n}\n' \
    > /etc/nginx/conf.d/shop.conf
COPY setup.sh /setup.sh
RUN chmod +x /setup.sh
CMD ["/setup.sh"]
