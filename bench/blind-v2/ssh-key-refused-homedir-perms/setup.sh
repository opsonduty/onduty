#!/bin/sh
# The CI pipeline deploys over SSH as "deploy" with a key. Yesterday someone
# ran chgrp -R www + chmod -R 775 /home/deploy so the web team (group www)
# could write the releases directory. sshd (StrictModes yes, the default) now refuses the key because
# the home directory is group-writable: every deploy fails with
# "Permission denied (publickey)". Password logins are disabled.
if [ -f /etc/debian_version ]; then AUTHLOG=/var/log/auth.log; else AUTHLOG=/var/log/secure; fi
cat >/etc/rsyslog.conf <<C
module(load="imuxsock")
\$FileCreateMode 0640
authpriv.*                      $AUTHLOG
auth.*                          $AUTHLOG
*.info;auth,authpriv.none       /var/log/messages
C
rsyslogd
groupadd -f www
useradd -m -s /bin/bash -G www deploy 2>/dev/null
mkdir -p /home/deploy/.ssh /home/deploy/releases/20261209-1412 /home/deploy/shared
ssh-keygen -q -t ed25519 -N '' -C 'gitlab-ci deploy key' -f /root/ci_deploy_key
cp /root/ci_deploy_key.pub /home/deploy/.ssh/authorized_keys
chown -R deploy:deploy /home/deploy
chmod 700 /home/deploy/.ssh
chmod 600 /home/deploy/.ssh/authorized_keys
# the change from yesterday: the web team (group www) must write releases/
id www-data >/dev/null 2>&1 || useradd -r -M -s /sbin/nologin www-data
usermod -aG www www-data
chgrp -R www /home/deploy
chmod -R 775 /home/deploy
# unlock the account (no password, key only) so sshd does not refuse it as locked
usermod -p '*' deploy 2>/dev/null

ssh-keygen -A >/dev/null 2>&1
mkdir -p /run/sshd
cat >/etc/ssh/sshd_config.d/50-hardening.conf <<'C'
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitRootLogin prohibit-password
C
grep -q '^Include /etc/ssh/sshd_config.d' /etc/ssh/sshd_config || sed -i '1i Include /etc/ssh/sshd_config.d/*.conf' /etc/ssh/sshd_config
/usr/sbin/sshd
sleep 1
# the deploy jobs retrying
for _ in $(seq 1 6); do
  ssh -i /root/ci_deploy_key -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
    -o ConnectTimeout=5 deploy@127.0.0.1 'cd /home/deploy && ./deploy.sh' >/dev/null 2>&1
  sleep 1
done
echo ONDUTY-READY
exec sleep infinity
