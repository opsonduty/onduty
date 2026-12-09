# onduty report: web1

Debian GNU/Linux 12 · kernel 6.1.0 · up 3d4h · 2 CPUs · 2026-12-09 20:00 UTC

**2 problems found: 1 critical, 1 warning, 0 info.**

## 1. [CRITICAL] Filesystem full or almost full

**What's wrong:** /data (tmpfs on tmpfs) is 100% full: 0B free of 32M, inodes 1% used

**Likely root cause:** Something is writing to /data faster than it is cleaned up.

**Suggested next steps** (onduty did not run these):

1. Find what grew: sudo du -xh --max-depth=2 /data

**Evidence:**

- **[E1]** `statfs(/data)`

  ```
  Filesystem  Type  Size  Used  Avail  Use%
  tmpfs  tmpfs  32M  32M  0B  100%
  ```

## 2. [WARNING] TLS certificate expiring or expired

**What's wrong:** Certificate for shop.example.test expires in 10 days

**Evidence:**

- **[E2]** `/etc/ssl/shop/fullchain.pem`

  ```
  notAfter=...
  ```

## Collectors

| collector | status | note |
|---|---|---|
| host | ok |  |
| systemd_failed | unavailable | systemctl not installed (no systemd) |
