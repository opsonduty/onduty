ARG BASE=debian:12
FROM ${BASE}
RUN if command -v apt-get >/dev/null; then \
      apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends mariadb-server mariadb-client procps \
      && rm -rf /var/lib/apt/lists/*; \
    else pm=$(command -v dnf || command -v yum); $pm install -y mariadb-server mariadb procps-ng && $pm clean all; fi
COPY setup.sh /setup.sh
RUN chmod +x /setup.sh
CMD ["/setup.sh"]
