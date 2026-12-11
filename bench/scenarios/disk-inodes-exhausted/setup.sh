#!/bin/sh
# /srv (a 256 MiB tmpfs limited to 4096 inodes, see docker.flags, like a
# small ext4 volume formatted with few inodes) still has almost all its
# bytes free, but the shop's session handler writes one tiny file per
# visitor into /srv/shop/var/sessions and nothing ever deletes them. Every
# inode is used: new files fail with "No space left on device" while df -h
# shows the volume nearly empty.
# Noise: the shop's code and a 20 MiB upload in /srv/shop/uploads.
mkdir -p /srv/shop/var/sessions /srv/shop/uploads /srv/shop/app /var/log
for f in index.php cart.php checkout.php config.php; do echo '<?php // shop' > /srv/shop/app/$f; done
head -c 20971520 /dev/urandom > /srv/shop/uploads/catalog-2026.pdf
cd /srv/shop/var/sessions || exit 1
i=0
while echo 'cart|a:0:{}' > sess_$(printf '%08x' $i) 2>/dev/null; do i=$((i + 1)); done
echo "$(date -Is) shop[812]: PHP Warning: session_start(): open(/srv/shop/var/sessions/sess_9f2c, O_RDWR) failed: No space left on device (28)" >> /var/log/app.log
echo ONDUTY-READY
exec sleep infinity
