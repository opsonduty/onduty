FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends nginx openssl \
    && rm -rf /var/lib/apt/lists/*
RUN printf 'server {\n  listen 8443 ssl;\n  server_name shop.example.test;\n  ssl_certificate /etc/ssl/shop/fullchain.pem;\n  ssl_certificate_key /etc/ssl/shop/privkey.pem;\n  root /var/www/html;\n}\n' \
    > /etc/nginx/conf.d/shop.conf
COPY setup.sh /setup.sh
RUN chmod +x /setup.sh
CMD ["/setup.sh"]
