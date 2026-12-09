FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends nginx \
    && rm -rf /var/lib/apt/lists/*
# A typo introduced by a config change: "locaton" instead of "location".
RUN printf 'server {\n  listen 8080;\n  server_name shop.example.test;\n  locaton / {\n    root /var/www/html;\n  }\n}\n' \
    > /etc/nginx/conf.d/shop.conf
COPY setup.sh /setup.sh
RUN chmod +x /setup.sh
CMD ["/setup.sh"]
