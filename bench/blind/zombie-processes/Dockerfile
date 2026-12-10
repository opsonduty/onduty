ARG BASE=debian:12
FROM ${BASE}
RUN cp "$(command -v sleep)" /usr/local/bin/queue-supervisor \
    && cp "$(command -v sleep)" /usr/local/bin/queue-job
COPY setup.sh /setup.sh
RUN chmod +x /setup.sh
CMD ["/setup.sh"]
