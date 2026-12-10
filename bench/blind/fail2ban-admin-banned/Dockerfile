ARG BASE=debian:12
FROM ${BASE}
RUN if command -v apt-get >/dev/null; then \
      apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends fail2ban nftables netbase \
      && rm -rf /var/lib/apt/lists/*; \
    else dnf install -y epel-release && dnf install -y fail2ban-server nftables && dnf clean all; fi
COPY setup.sh /setup.sh
RUN chmod +x /setup.sh
CMD ["/setup.sh"]
