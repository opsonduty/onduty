ARG BASE=debian:12
FROM ${BASE}
RUN if command -v apt-get >/dev/null; then \
      echo "postfix postfix/main_mailer_type select Internet Site" | debconf-set-selections \
      && echo "postfix postfix/mailname string shop.example.test" | debconf-set-selections \
      && apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends postfix \
      && rm -rf /var/lib/apt/lists/*; \
    elif command -v dnf >/dev/null; then dnf install -y postfix && dnf clean all; \
    else yum install -y postfix rsyslog && yum clean all; fi
# EL7's Postfix 2.10 predates maillog_file (3.4): it logs only through
# syslog, so EL7 gets rsyslog, as on a real CentOS 7 box (mail.* to
# /var/log/maillog). setup.sh starts it there.
COPY setup.sh /setup.sh
RUN chmod +x /setup.sh
CMD ["/setup.sh"]
