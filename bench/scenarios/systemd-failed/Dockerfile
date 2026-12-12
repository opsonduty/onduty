ARG BASE=debian:12
FROM ${BASE}
# A server booted with systemd (PID 1) and D-Bus, as on a real host. On the
# RHEL family "dbus" brings that release's system bus: dbus-broker on EL9,
# dbus-daemon on EL8 (which has no dbus-broker package), dbus on EL7.
RUN if command -v apt-get >/dev/null; then \
      apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends systemd systemd-sysv dbus \
      && rm -rf /var/lib/apt/lists/*; \
    else pm=$(command -v dnf || command -v yum); $pm install -y systemd dbus && $pm clean all; fi
COPY report-exporter queue-worker /usr/local/bin/
COPY report-exporter.service queue-worker.service onduty-ready.service /etc/systemd/system/
RUN chmod 755 /usr/local/bin/report-exporter /usr/local/bin/queue-worker \
 && systemctl enable report-exporter.service queue-worker.service onduty-ready.service \
 && systemctl mask getty@tty1.service console-getty.service systemd-logind.service 2>/dev/null; true
# systemd needs to write its own cgroup (see docker.flags: SYS_ADMIN and
# the container's private cgroup namespace; nothing outside it).
CMD ["/bin/sh", "-c", "mount -o remount,rw /sys/fs/cgroup && exec /sbin/init"]
