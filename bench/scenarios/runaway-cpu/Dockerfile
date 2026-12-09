FROM debian:bookworm-slim
RUN printf '#!/bin/sh\nwhile :; do :; done\n' > /usr/local/bin/report-worker \
    && chmod +x /usr/local/bin/report-worker
COPY setup.sh /setup.sh
RUN chmod +x /setup.sh
CMD ["/setup.sh"]
