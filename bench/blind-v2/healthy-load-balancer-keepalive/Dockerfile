ARG BASE=debian:12
FROM ${BASE}
RUN if command -v apt-get >/dev/null; then \
      apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends nginx curl python3 iproute2 procps \
      && rm -rf /var/lib/apt/lists/*; \
    else pm=$(command -v dnf || command -v yum); $pm install -y nginx python3 iproute procps-ng && $pm clean all; fi
COPY setup.sh /setup.sh
COPY lb-pool.py /usr/local/lib/lb-pool.py
RUN chmod +x /setup.sh
CMD ["/setup.sh"]
