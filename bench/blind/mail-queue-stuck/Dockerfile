ARG BASE=debian:12
FROM ${BASE}
RUN if command -v apt-get >/dev/null; then \
      echo "postfix postfix/main_mailer_type select Internet Site" | debconf-set-selections \
      && echo "postfix postfix/mailname string web01.example.com" | debconf-set-selections \
      && apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends postfix \
      && rm -rf /var/lib/apt/lists/*; \
    else dnf install -y postfix && dnf clean all; fi
COPY setup.sh /setup.sh
RUN chmod +x /setup.sh
CMD ["/setup.sh"]
