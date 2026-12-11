#!/bin/sh
# The certificate sync job has failed every night for 12 nights: the
# certificate directory it copies was moved. cron mails each failure to
# root, as it should, but nobody reads root's local mailbox: 12 unread
# mails from cron pile up in /var/mail/root.
# Noise: a weekly disk report whose mails root did read, and a personal
# mail that mentions an error (not from cron).
mkdir -p /usr/local/bin /var/mail
cat > /usr/local/bin/cert-sync.sh <<'S'
#!/bin/sh
rsync -a /etc/letsencrypt/live/ backup@10.0.0.20:/srv/certs/
S
printf '#!/bin/sh\ndf -h\n' > /usr/local/bin/disk-report.sh
chmod 755 /usr/local/bin/*.sh
cat > /etc/cron.d/ops <<'C'
MAILTO=root
10 4 * * * root /usr/local/bin/cert-sync.sh
0 7 * * 1 root /usr/local/bin/disk-report.sh
C
chmod 644 /etc/cron.d/ops
touch -d '60 days ago' /etc/cron.d/ops
h=$(hostname)
mbox=/var/mail/root
cronmail() { # cronmail <days ago> <time> <command> <status> : body on stdin
  d=$(date -d "$1 days ago" +%F)
  {
    echo "From root@$h  $(date -d "$d $2" '+%a %b %e %H:%M:%S %Y')"
    echo "Return-Path: <root@$h>"
    echo "X-Original-To: root"
    echo "Delivered-To: root@$h"
    echo "Received: by $h (Postfix, from userid 0)"
    echo "	id 4F2A1C0E1$1; $(date -d "$d $2" -R)"
    echo "From: root@$h (Cron Daemon)"
    echo "To: root@$h"
    echo "Subject: Cron <root@$h> $3"
    echo "MIME-Version: 1.0"
    echo "Content-Type: text/plain; charset=UTF-8"
    echo "Content-Transfer-Encoding: 8bit"
    echo "X-Cron-Env: <MAILTO=root>"
    echo "X-Cron-Env: <SHELL=/bin/sh>"
    echo "Message-Id: <20261201041001.4F2A1C0E1$1@$h>"
    echo "Date: $(date -d "$d $2" -R)"
    [ -n "$4" ] && echo "Status: $4"
    echo
    cat
    echo
  } >> $mbox
}
for w in 5 4 3 2; do
  df -h / | cronmail $((w * 7 + 1)) 07:00 /usr/local/bin/disk-report.sh RO
done
for d in 12 11 10 9 8 7 6 5 4 3 2 1; do
  cronmail $d 04:10 /usr/local/bin/cert-sync.sh "" <<'B'
rsync: [sender] change_dir "/etc/letsencrypt/live" failed: No such file or directory (2)
rsync error: some files/attrs were not transferred (see previous errors) (code 23) at main.c(1338) [sender=3.2.7]
B
done
{
  echo "From maria@example.org  $(date -d '2 days ago' '+%a %b %e %H:%M:%S %Y')"
  echo "From: Maria <maria@example.org>"
  echo "To: root@$h"
  echo "Subject: invoice page"
  echo "Date: $(date -d '2 days ago' -R)"
  echo
  echo "Hi, customers see an error on the invoice page since Monday, can you look?"
  echo
} >> $mbox
chown root:mail $mbox 2>/dev/null; chmod 600 $mbox
if command -v cron >/dev/null; then cron; else crond; fi
echo ONDUTY-READY
exec sleep infinity
