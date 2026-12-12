ARG BASE=debian:12
FROM ${BASE}
RUN if command -v apt-get >/dev/null; then \
      apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends mariadb-server mariadb-client \
      && rm -rf /var/lib/apt/lists/*; \
    else pm=$(command -v dnf || command -v yum); $pm install -y mariadb-server mariadb && $pm clean all; fi
# A small max_connections, as on a VPS tuned to save memory.
RUN d=/etc/mysql/mariadb.conf.d; [ -d $d ] || d=/etc/my.cnf.d; \
    printf '[mysqld]\nmax_connections = 10\n' > $d/60-shop.cnf
COPY setup.sh /setup.sh
RUN chmod +x /setup.sh
CMD ["/setup.sh"]
