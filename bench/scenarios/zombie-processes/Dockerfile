ARG BASE=debian:12
FROM ${BASE}
COPY setup.sh /setup.sh
RUN chmod +x /setup.sh && cp "$(command -v sleep)" /usr/local/bin/queue-worker
CMD ["/setup.sh"]
