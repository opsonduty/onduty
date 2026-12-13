ARG BASE=debian:12
FROM ${BASE}
RUN if command -v apt-get >/dev/null; then \
      apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends procps \
      && rm -rf /var/lib/apt/lists/*; \
    else pm=$(command -v dnf || command -v yum); $pm install -y procps-ng util-linux && $pm clean all; fi
COPY setup.sh /setup.sh
RUN chmod +x /setup.sh
CMD ["/setup.sh"]
