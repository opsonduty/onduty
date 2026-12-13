#!/bin/sh
# HEALTHY. A public VPS with SSH on port 22: the auth log is full of the
# internet's background noise (thousands of pre-auth probes for root, admin,
# oracle, ubnt... from dozens of addresses over the last day). Harmless:
# password and keyboard-interactive logins are disabled, so a probe can never
# succeed, and none ever did. The admin logs in with a key as usual and the
# web site works. Nothing here needs action.
if [ -f /etc/debian_version ]; then AUTHLOG=/var/log/auth.log; else AUTHLOG=/var/log/secure; fi
H=$(hostname)

# sshd: keys only
ssh-keygen -A >/dev/null 2>&1
mkdir -p /run/sshd
cat >/etc/ssh/sshd_config.d/10-keys-only.conf <<'C'
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitRootLogin prohibit-password
MaxAuthTries 3
C
grep -q '^Include /etc/ssh/sshd_config.d' /etc/ssh/sshd_config || sed -i '1i Include /etc/ssh/sshd_config.d/*.conf' /etc/ssh/sshd_config
useradd -m -s /bin/bash admin 2>/dev/null
usermod -p '*' admin 2>/dev/null
mkdir -p /home/admin/.ssh
ssh-keygen -q -t ed25519 -N '' -C 'admin@laptop' -f /root/admin_key
cp /root/admin_key.pub /home/admin/.ssh/authorized_keys
chown -R admin:admin /home/admin/.ssh && chmod 700 /home/admin/.ssh && chmod 600 /home/admin/.ssh/authorized_keys

# the last 24 hours of probes, as rsyslog wrote them
# newer OpenSSH logs per-connection lines as sshd-session
P=sshd; { [ -e /usr/lib/openssh/sshd-session ] || [ -e /usr/libexec/openssh/sshd-session ]; } && P=sshd-session
awk -v prog="$P" -v host="$H" -v now="$(date +%s)" 'BEGIN {
  srand(42)
  split("root administrator oracle ubnt test user postgres git ftpuser support pi guest ubuntu centos deploy www mysql jenkins hadoop minecraft", users, " ")
  n = 0
  for (k = 0; k < 4200; k++) {
    t = now - 86400 + int(k * 86000 / 4200) + int(rand() * 15)
    r = int(rand() * 40)
    if (r < 14) ip = "203.0.113." (10 + r * 7)
    else if (r < 28) ip = "198.51.100." (100 + r)
    else ip = "192.0.2." (20 + r * 3)
    u = users[1 + int(rand() * 20)]
    port = 30000 + int(rand() * 35000)
    pid = 20000 + k * 3
    ts = strftime("%b %e %H:%M:%S", t)
    if (u == "root") {
      printf "%s %s %s[%d]: Connection closed by authenticating user root %s port %d [preauth]\n", ts, host, prog, pid, ip, port
    } else if (rand() < 0.15) {
      printf "%s %s %s[%d]: error: kex_exchange_identification: Connection closed by remote host\n", ts, host, prog, pid
      printf "%s %s %s[%d]: Connection closed by %s port %d\n", ts, host, prog, pid, ip, port
    } else {
      printf "%s %s %s[%d]: Invalid user %s from %s port %d\n", ts, host, prog, pid, u, ip, port
      printf "%s %s %s[%d]: Received disconnect from %s port %d:11: Bye Bye [preauth]\n", ts, host, prog, pid, ip, port
      printf "%s %s %s[%d]: Disconnected from invalid user %s %s port %d [preauth]\n", ts, host, prog, pid, u, ip, port
    }
    if (k % 1400 == 700) {
      printf "%s %s %s[%d]: Accepted publickey for admin from 198.51.100.7 port %d ssh2: ED25519 SHA256:Qm4xY2Lr8vXcPz0kTn3sW7bHj9eFdGa1uKiO5pRtZyc\n", ts, host, prog, pid + 1, port
      printf "%s %s %s[%d]: pam_unix(sshd:session): session opened for user admin(uid=1000) by (uid=0)\n", ts, host, prog, pid + 1
    }
  }
}' >"$AUTHLOG"
chmod 640 "$AUTHLOG"

cat >/etc/rsyslog.conf <<C
module(load="imuxsock")
module(load="builtin:omfile" Template="RSYSLOG_TraditionalFileFormat")
authpriv.*                      $AUTHLOG
auth.*                          $AUTHLOG
*.info;auth,authpriv.none       /var/log/messages
C
rsyslogd
/usr/sbin/sshd
[ -f /etc/debian_version ] && rm -f /etc/nginx/sites-enabled/default
mkdir -p /var/www/site && echo '<h1>Example Ltd</h1>' >/var/www/site/index.html
printf 'server {\n    listen 80;\n    server_name www.example.com;\n    root /var/www/site;\n}\n' >/etc/nginx/conf.d/site.conf
nginx
sleep 1
# the admin's real login this morning
ssh -i /root/admin_key -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
  admin@127.0.0.1 'uptime' >/dev/null 2>&1
for _ in $(seq 1 5); do curl -s -o /dev/null -H 'Host: www.example.com' http://127.0.0.1/; done
echo ONDUTY-READY
exec sleep infinity
