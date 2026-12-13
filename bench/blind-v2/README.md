# Blind holdout scenarios, set 2

12 scenarios, written by an agent that was given only the public spec:
`README.md`, `CONTRIBUTING.md`, the first blind set in `bench/blind/` (as a
format reference) and the harness and scorer (`bench/run.sh`,
`bench/score/`). It did not read `playbooks/`, `internal/`, `cmd/`,
`bench/scenarios/` or any onduty report in `bench/out/`, and did not run
onduty against these scenarios. Do not tune onduty against them: they
measure generalisation to failures it was not built for.

The failure modes were chosen to be outside the list of checks in the
README and different from `bench/blind/`. Three are healthy servers with
alarming-looking noise, which must report nothing.

Finding ids in `expected.yaml` are descriptive labels only: this set is meant
to be scored with `score -any` (keywords against any finding). Each entry
needs one of its keywords in some finding; listing several entries means a
pass needs the culprit AND the problem. `bench/run.sh` turns on `-any` only
for a set named exactly `blind`, so running this set needs that check to
cover `blind-v2` too.

    SCEN_DIR=bench/blind-v2 bench/matrix.sh

| scenario | kind | problem |
|---|---|---|
| mariadb-table-crashed | broken | MariaDB up, but the index of the MyISAM table `wordpress.wp_options` is corrupt (error 126, auto-recovery off): every page fails |
| php-fpm-socket-mismatch | broken | after a PHP upgrade nginx still passes PHP to the old version's socket (`php7.4-fpm.sock` / remi `php74`): every .php is a 502 |
| nginx-open-files-limit | broken | `worker_rlimit_nofile 128` with long keep-alive clients: nginx's worker is out of file descriptors ("Too many open files") |
| ssh-key-refused-homedir-perms | broken | `chmod -R 775 /home/deploy`: sshd StrictModes refuses the deploy key, CI deploys fail |
| rootfs-read-only | broken | root filesystem mounted read-only: uploads, sessions, page cache and exports fail with EROFS while static pages still load |
| hostname-not-in-hosts | broken | hostname `web01.shop.example` missing from `/etc/hosts` (old `vps-4821` name; NSS has no myhostname fallback): "sudo: unable to resolve host" |
| tls-name-mismatch | broken | `shop.example.com` served with the old domain's certificate (`oldshop.example`, not expired): name mismatch |
| upload-body-too-large | broken | nginx's default `client_max_body_size` (1m) rejects photo uploads with 413 |
| user-nproc-limit | broken | hosting account `shopacct` at its nproc limit (40) from hung `img-resize` runs: its cron and shells cannot fork |
| healthy-ssh-key-only-noise | healthy | thousands of SSH pre-auth probes in the auth log; password logins are disabled and only the admin's key logged in |
| healthy-apache-disabled | healthy | apache installed but disabled on purpose, nginx serves port 80; apache's "Address already in use" errors are 3 weeks old |
| healthy-load-balancer-keepalive | healthy | ~160 keep-alive connections and TIME_WAITs from two addresses: the provider's load balancers, not a flood |

Bench limits: containers share the host kernel, so a read-only root is
Docker's `--read-only` (with tmpfs for `/run`, `/tmp`, `/var/log`) rather
than an ext4 remount after I/O errors, and the load balancers are addresses
on `lo` (`--cap-add NET_ADMIN`).
