#!/bin/sh
# A worker left in debug mode writes 1 MiB/s to its log on /data (1 GiB
# tmpfs). The volume is only a few percent full, so a plain threshold check
# sees nothing; the trend says it will be full in about a quarter of an hour.
mkdir -p /data/logs /data/backups
dd if=/dev/zero of=/data/backups/site-archive.tar bs=1M count=40 2>/dev/null
touch -d '2 days ago' /data/backups/site-archive.tar
cat > /usr/local/bin/worker <<'W'
#!/bin/sh
exec 3>>/data/logs/worker-debug.log
while :; do head -c 1048576 /dev/zero >&3; sleep 1; done
W
chmod +x /usr/local/bin/worker
/usr/local/bin/worker &
sleep 2
touch /tmp/onduty-ready
exec sleep infinity
