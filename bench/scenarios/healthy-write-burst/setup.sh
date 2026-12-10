#!/bin/sh
# A one-off write burst while onduty runs, like apt unpacking packages or a
# backup writing its archive: 40 MiB on /data (1 GiB tmpfs) in a fraction
# of a second, then nothing. A two-sample check (5 s apart) sees ~8 MiB/s
# and "full in 2 minutes"; /data is not filling up. Report nothing.
#
# The burst is timed to land 1 s after onduty starts, so every run tests it.
mkdir -p /data/var-cache
cat > /usr/local/bin/burst-when-onduty-runs <<'W'
#!/bin/sh
while :; do
  for c in /proc/[0-9]*/comm; do
    if [ "$(cat "$c" 2>/dev/null)" = onduty ]; then
      sleep 1
      head -c 41943040 /dev/zero > /data/var-cache/packages.tar
      exit 0
    fi
  done
  sleep 0.1
done
W
chmod +x /usr/local/bin/burst-when-onduty-runs
/usr/local/bin/burst-when-onduty-runs &
touch /tmp/onduty-ready
exec sleep infinity
