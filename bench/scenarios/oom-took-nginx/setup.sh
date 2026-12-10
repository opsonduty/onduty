#!/bin/sh
# Cause and effect: a runaway report job fills the 64 MiB memory limit (see
# docker.flags) and the OOM killer takes nginx down first (nginx runs with
# oom_score_adj=1000, so it is always picked before anything else), then the
# job itself. nginx logs at most "worker exited on signal 9" (only if the
# master outlives a worker), never the reason.
# Noise: old [error]/[warn] lines in nginx's log, a healthy 60-day cert.
mkdir -p /etc/ssl/shop /var/log/nginx
openssl req -x509 -newkey rsa:2048 -nodes -days 60 -subj "/CN=shop.example.test" \
  -keyout /etc/ssl/shop/privkey.pem -out /etc/ssl/shop/fullchain.pem 2>/dev/null
cat >> /var/log/nginx/error.log <<'LOG'
2026/12/07 11:20:31 [error] 812#812: *311 connect() failed (111: Connection refused) while connecting to upstream
2026/12/08 18:45:02 [warn] 812#812: *902 a client request body is buffered to a temporary file
LOG
sh -c 'echo 1000 > /proc/self/oom_score_adj; exec nginx'
sleep 1
# The report job (tail /dev/zero grows without bound). The container starts at
# oom_score_adj=-500 to protect PID 1 and docker exec probes; the job raises
# itself back to 0. OOM badness is about rss + adj*limit_pages/1000: nginx at
# 1000 (~1k + 16k pages) outranks the job at 0 (up to ~16k pages), which
# outranks everything at -500. Any higher value for the job would kill it
# before nginx.
sh -c 'echo 0 > /proc/self/oom_score_adj; exec tail /dev/zero'
echo "$(date -Is) cron[90]: report job exited with status $?" >> /var/log/app.log
touch /tmp/onduty-ready
exec sleep infinity
