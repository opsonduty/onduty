#!/bin/sh
# The VPS was renamed in the provider's panel to web01.shop.example (hostname,
# docker.flags), but /etc/hosts was rewritten from an old backup and still
# names the old vps-4821.hosting.example. The hostname resolves nowhere: sudo
# hangs and warns "unable to resolve host", and anything that looks up its
# own name (mail, Java, cluster tools) breaks.
if [ -f /etc/debian_version ]; then AUTHLOG=/var/log/auth.log; else AUTHLOG=/var/log/secure; fi
cat >/etc/rsyslog.conf <<C
module(load="imuxsock")
authpriv.*                      $AUTHLOG
auth.*                          $AUTHLOG
*.info;auth,authpriv.none       /var/log/messages
C
rsyslogd
cat >/etc/hosts <<'C'
127.0.0.1	localhost
::1	localhost ip6-localhost ip6-loopback
ff02::1	ip6-allnodes
ff02::2	ip6-allrouters
# restored from backup 2024-03-02
127.0.1.1	vps-4821.hosting.example vps-4821
C
# the provider's image has a plain "hosts: files dns" (no nss-myhostname
# fallback; Debian has none by default either)
sed -i 's/^\(hosts:.*\) myhostname/\1/; s/^hosts:.*myhostname\(.*\)/hosts:      files dns\1/' /etc/nsswitch.conf
useradd -m -s /bin/bash ops 2>/dev/null
cat >/etc/sudoers.d/ops <<'C'
# fleet sudoers, the same file on every server (host-qualified rules elsewhere)
Defaults fqdn
ops ALL=(ALL) NOPASSWD: ALL
C
chmod 440 /etc/sudoers.d/ops
# the admin and the nightly scripts using sudo
for _ in 1 2 3 4; do
  su - ops -c 'sudo -n /usr/bin/true' >>/var/log/ops-sudo.log 2>&1
done
# the nightly backup job pipes its output to syslog
su - ops -c 'sudo -n /usr/bin/true' 2>&1 | logger -t nightly-backup
echo ONDUTY-READY
exec sleep infinity
