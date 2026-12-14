# Benchmark

How onduty is tested, scenario by scenario. The [README](../README.md#benchmark) has the summary.

39 scenarios, each a container that breaks itself the way production servers do, run on Ubuntu 24.04, Debian 12, AlmaLinux 9 and Rocky 9. Every playbook has unit tests, and a new playbook needs a scenario ([CONTRIBUTING.md](../CONTRIBUTING.md)). Two existing checks have none yet and are listed there as known gaps: high load, and OOM kills inside other containers. Ten scenarios are **healthy servers full of everyday noise** (old errors in logs, bot traffic, Docker DNS, weekly cron jobs, backups and cleanup jobs, write bursts, a busy box under its memory limit, a web server disabled on purpose) that must report nothing.

Two separate **blind sets**, written by a separate AI agent that never saw onduty's code and never used for tuning, keep the score honest. Their misses are listed below, not hidden.

## Running it

`bench/run.sh` runs one distro (`DISTRO=almalinux:9`), `bench/matrix.sh` all of
them. Needs Docker. Runs are parallel-safe: each gets its own container names
and output directory (`bench/out/run-<id>/`; `bench/out/latest` is the newest).

| Run | Command |
|---|---|
| All four distros, as root | `bench/matrix.sh` |
| As a non-root user | `AS_USER=nobody bench/matrix.sh` |
| Blind holdout v1 | `SCEN_DIR=bench/blind bench/matrix.sh` |
| Blind holdout v2 | `SCEN_DIR=bench/blind-v2 bench/matrix.sh` |
| Older releases | `EXTENDED=1 bench/matrix.sh` |
| arm64 | `ARCH=arm64 bench/run.sh ...` |

## On a real VM

The checks were also run on a real Ubuntu 24.04 VM (systemd, Docker host), not a container, before v0.1.1: a unit whose `ExecStart=/bin/false` failed, load from six `yes` processes on two CPUs, a tmpfs out of inodes, a tmpfs filling at about 1 MB/s, and nginx under systemd serving a self-signed certificate valid for 3 days were each reported, with the failed unit, the busiest command, the directory full of files, the file and its writer, and the certificate named. `--offline` was checked with tcpdump on every interface: 0 packets from onduty. Masking was checked by pointing `ANTHROPIC_BASE_URL` at a local fake API and running a process whose command line held a password and a token: neither appeared in the request onduty sent.

## Main matrix

Each scenario in `bench/scenarios/` is a container that breaks itself (or, for
`healthy`, doesn't); onduty runs inside it with `--no-llm` and must name every
root cause and nothing else (`exact: true`: an extra finding is a failure).
The `healthy` scenarios are working servers with noise that looks
like trouble (weeks-old errors, bot traffic, Docker's 127.0.0.11 resolver,
weekly and monthly cron jobs, backups being written, cleanup jobs, old
syslog errors and read cron mail, a non-root run, a one-off write burst
like an apt upgrade or a backup, a busy box under its memory limit after a
big read, an Apache disabled weeks ago with its old errors still in the log):
onduty must report nothing.

**As root:**

| scenario | ubuntu:24.04 | debian:12 | almalinux:9 | rockylinux:9 |
|---|---|---|---|---|
| blind-burned-healthy-apache-disabled | ✅ | ✅ | ✅ | ✅ |
| blind-burned-mysql-too-many-connections | ✅ | ✅ | ✅ | ✅ |
| blind-burned-php-fpm-exhausted | ✅ | ✅ | ✅ | ✅ |
| blind-burned-port-conflict | ✅ | ✅ | ✅ | ✅ |
| cron-backup-tiny | ✅ | ✅ | ✅ | ✅ |
| cron-mail-piling | ✅ | ✅ | ✅ | ✅ |
| cron-output-stale | ✅ | ✅ | ✅ | ✅ |
| cron-silent-failure | ✅ | ✅ | ✅ | ✅ |
| cron-syslog-errors | ✅ | ✅ | ✅ | ✅ |
| disk-filling | ✅ | ✅ | ✅ | ✅ |
| disk-full | ✅ | ✅ | ✅ | ✅ |
| disk-full-cert-expiring | ✅ | ✅ | ✅ | ✅ |
| disk-inodes-exhausted | ✅ | ✅ | ✅ | ✅ |
| dns-resolver-broken | ✅ | ✅ | ✅ | ✅ |
| fail2ban-banning-admin | ✅ | ✅ | ✅ | ✅ |
| healthy | ✅ | ✅ | ✅ | ✅ |
| healthy-bot-traffic | ✅ | ✅ | ✅ | ✅ |
| healthy-cron-outputs | ✅ | ✅ | ✅ | ✅ |
| healthy-cron-schedules | ✅ | ✅ | ✅ | ✅ |
| healthy-docker-dns | ✅ | ✅ | ✅ | ✅ |
| healthy-memory-busy | ✅ | ✅ | ✅ | ✅ |
| healthy-non-root | ✅ | ✅ | ✅ | ✅ |
| healthy-old-errors | ✅ | ✅ | ✅ | ✅ |
| healthy-write-burst | ✅ | ✅ | ✅ | ✅ |
| mail-queue-stuck | ✅ | ✅ | ✅ | ✅ |
| memory-thrashing | ✅ | ✅ | ✅ | ✅ |
| mysql-too-many-connections | ✅ | ✅ | ✅ | ✅ |
| nginx-crashed | ✅ | ✅ | ✅ | ✅ |
| oom-kill | ✅ | ✅ | ✅ | ✅ |
| oom-took-nginx | ✅ | ✅ | ✅ | ✅ |
| php-fpm-pool-exhausted | ✅ | ✅ | ✅ | ✅ |
| pkg-manager-lock-stuck | ✅ | ✅ | ✅ | ✅ |
| port-conflict | ✅ | ✅ | ✅ | ✅ |
| runaway-cpu | ✅ | ✅ | ✅ | ✅ |
| ssl-expiring | ✅ | ✅ | ✅ | ✅ |
| systemd-failed | ✅ | ✅ | ✅ | ✅ |
| time-drift | ✅ | ✅ | ✅ | ✅ |
| webroot-permissions | ✅ | ✅ | ✅ | ✅ |
| zombie-processes | ✅ | ✅ | ✅ | ✅ |
| **score** | **39/39** | **39/39** | **39/39** | **39/39** |

**As `nobody`** (`AS_USER=nobody bench/matrix.sh`):

| scenario | ubuntu:24.04 | debian:12 | almalinux:9 | rockylinux:9 |
|---|---|---|---|---|
| blind-burned-healthy-apache-disabled | ✅ | ✅ | ✅ | ✅ |
| blind-burned-mysql-too-many-connections | ✅ | ✅ | ✅ | ✅ |
| blind-burned-php-fpm-exhausted | ❌ | ❌ | ❌ | ❌ |
| blind-burned-port-conflict | ❌ | ❌ | ❌ | ❌ |
| cron-backup-tiny | ✅ | ✅ | ✅ | ✅ |
| cron-mail-piling | ❌ | ❌ | ❌ | ❌ |
| cron-output-stale | ✅ | ✅ | ✅ | ✅ |
| cron-silent-failure | ✅ | ✅ | ✅ | ✅ |
| cron-syslog-errors | ✅ | ✅ | ✅ | ✅ |
| disk-filling | ✅ | ✅ | ✅ | ✅ |
| disk-full | ✅ | ✅ | ✅ | ✅ |
| disk-full-cert-expiring | ✅ | ✅ | ✅ | ✅ |
| disk-inodes-exhausted | ✅ | ✅ | ✅ | ✅ |
| dns-resolver-broken | ✅ | ✅ | ✅ | ✅ |
| fail2ban-banning-admin | ✅ | ✅ | ✅ | ✅ |
| healthy | ✅ | ✅ | ✅ | ✅ |
| healthy-bot-traffic | ✅ | ✅ | ✅ | ✅ |
| healthy-cron-outputs | ✅ | ✅ | ✅ | ✅ |
| healthy-cron-schedules | ✅ | ✅ | ✅ | ✅ |
| healthy-docker-dns | ✅ | ✅ | ✅ | ✅ |
| healthy-memory-busy | ✅ | ✅ | ✅ | ✅ |
| healthy-non-root | ✅ | ✅ | ✅ | ✅ |
| healthy-old-errors | ✅ | ✅ | ✅ | ✅ |
| healthy-write-burst | ✅ | ✅ | ✅ | ✅ |
| mail-queue-stuck | ✅ | ✅ | ✅ | ✅ |
| memory-thrashing | ✅ | ✅ | ✅ | ✅ |
| mysql-too-many-connections | ✅ | ✅ | ✅ | ✅ |
| nginx-crashed | ❌ | ❌ | ✅ | ✅ |
| oom-kill | ✅ | ✅ | ✅ | ✅ |
| oom-took-nginx | ✅ | ✅ | ✅ | ✅ |
| php-fpm-pool-exhausted | ✅ | ✅ | ✅ | ✅ |
| pkg-manager-lock-stuck | ✅ | ✅ | ✅ | ✅ |
| port-conflict | ❌ | ❌ | ❌ | ❌ |
| runaway-cpu | ✅ | ✅ | ✅ | ✅ |
| ssl-expiring | ✅ | ✅ | ✅ | ✅ |
| systemd-failed | ✅ | ✅ | ✅ | ✅ |
| time-drift | ✅ | ✅ | ✅ | ✅ |
| webroot-permissions | ✅ | ✅ | ✅ | ✅ |
| zombie-processes | ✅ | ✅ | ✅ | ✅ |
| **score** | **34/39** | **34/39** | **35/39** | **35/39** |

The non-root misses are expected, and each report says what it could not
see under "Limited visibility":

- **nginx-crashed** (Debian/Ubuntu): the nginx error log is readable only by
  root and `adm`, so onduty reports nginx down but cannot see why.
- **port-conflict, blind-burned-port-conflict**: the port is held by a root
  process whose open files a non-root user cannot read (`ss -ltnp` has the
  same limit), so onduty cannot name the holder. On Debian/Ubuntu the
  unreadable error log also hides the "Address already in use".
- **blind-burned-php-fpm-exhausted**: the full pool is found, but the PHP-FPM
  slow log is root-only, so the slow script is not named.
- **cron-mail-piling**: root's mailbox (`/var/mail/root`, mode 0600) is
  root-only, so the unread cron mail in it cannot be counted.

As non-root the kernel log is also unavailable (`dmesg` is restricted), so
OOM kills are found through cgroup counters, without process names.

Both tables are from the same code (5377efd), with no reruns: every cell
is the first result on that code. (883dada, the release, adds only the
JSON debug section described below.) A scenario tells the harness it is
ready by printing a line to its log, so nothing runs inside the container
before onduty does (the earlier `docker exec` readiness probe could tip the
64 MiB OOM scenarios over before onduty ran).

## Memory thrashing, measured on repeat

The memory-thrashing scenario was
run 10 times on two distros: found **9/10 on AlmaLinux 8** and **10/10 on
Ubuntu 24.04**. The AlmaLinux miss is unexplained and under investigation:
`onduty facts` a few seconds later showed it clearly thrashing. A miss now
explains itself: when the playbook does not fire, the JSON report's `debug`
section records what was measured (refaults/s, major faults/s, stall,
memory left) and which gate blocked it. The rule fires on **any of three
signals**, because distros show thrashing differently: on EL8 as refaults
(about 50,000/s) and stall (7-12%), with few major faults; on Ubuntu as
major faults (about 6,800/s) with refaults under 7,000/s and stall under
1%. Healthy churn at the limit (up to 6,200 refaults/s, 37 major faults/s,
2% stall) stays below all three: tasks stalled 5% of the time, 10,000
refaults/s or 1,000 major faults/s.

## Blind holdout v1: 12/12 on all four distros

`bench/blind/` holds 12 scenarios written by a separate AI agent that
never saw onduty's code, only the public spec. onduty is never tuned
against them, so they measure how well it generalises to breakages it was
not built for. A scenario that gets fixed is "burned": it moves to
`bench/scenarios/` as `blind-burned-*` and no longer counts (3 so far).

| | ubuntu:24.04 | debian:12 | almalinux:9 | rockylinux:9 |
|---|---|---|---|---|
| **blind score** | **12/12** | **12/12** | **12/12** | **12/12** |

## Blind holdout v2: 2/11 on all four distros

`bench/blind-v2/` holds 12 scenarios (9 broken, 3 healthy) written by a
separate AI agent that never saw onduty's code. One, a healthy
server with Apache disabled on purpose, caught a false positive (a stopped
service was reported down from weeks-old errors); that is fixed and the
scenario is burned, so 11 count.

| | ubuntu:24.04 | debian:12 | almalinux:9 | rockylinux:9 |
|---|---|---|---|---|
| **blind-v2 score** | **2/11** | **2/11** | **2/11** | **2/11** |

Both healthy servers pass (no false positives). None of the 9 breakages is
found: onduty has no check for them yet. They are the known gaps below.

## Known gaps for v0.3

From blind-v2, the same on all four distros:

- **hostname-not-in-hosts**: the host name does not resolve (missing from
  `/etc/hosts`; "unable to resolve host").
- **mariadb-table-crashed**: a crashed MariaDB table (`wp_options`) that
  needs a repair.
- **nginx-open-files-limit**: nginx out of file descriptors ("Too many open
  files", `worker_rlimit_nofile`).
- **php-fpm-socket-mismatch**: nginx points at a PHP-FPM socket that does
  not exist (502 Bad Gateway).
- **rootfs-read-only**: the root filesystem remounted read-only (EROFS).
- **ssh-key-refused-homedir-perms**: sshd refuses a key because of the home
  directory's ownership or mode (775; StrictModes).
- **tls-name-mismatch**: a certificate that does not cover the server name
  it is served for.
- **upload-body-too-large**: uploads rejected by `client_max_body_size`
  (413).
- **user-nproc-limit**: a user at its process limit ("Resource temporarily
  unavailable", cannot fork).

And from the bench: **memory-thrashing** missed once in 10 runs on
AlmaLinux 8, cause not yet found (see above).

## Older releases and arm64

**What a container run tests.** Every scenario runs in a container, and
containers share the host's kernel. A run "on CentOS 7" tests CentOS 7's
**userland**: its paths (`/var/log/maillog`, `/var/run/yum.pid`), its tools
and their versions (Postfix 2.10, PHP 5.4, Python 3.6, nginx 1.18), its
config defaults and its log formats. It does **not** test CentOS 7's kernel:
`/proc`, cgroups, PSI and the kernel log all come from the bench host
(kernel 7.0, cgroup v2). Old-kernel behaviour, such as the pre-5.0 OOM
message ("Kill process ... or sacrifice child"), is covered by unit tests
only, from real log excerpts, not by the bench.

**Extended matrix** (`EXTENDED=1 bench/matrix.sh`, opt-in, as root):

| | ubuntu:22.04 | ubuntu:20.04 | debian:11 | almalinux:8 | rockylinux:8 | centos:7 |
|---|---|---|---|---|---|---|
| **score** | **38/38** | **38/38** | **38/38** | **36/38** ¹ | **37/38** ¹ | **37/37** ² |

¹ Measured before the last fix. `systemd-failed` failed on both EL8s on a
false disk-filling finding: EL8's `dnf makecache --timer` was downloading
repo metadata at boot. That is fixed (a distro's own scheduled job is not a
disk filling up, nor a runaway process, in its first 15 minutes) and the
scenario now passes 3 of 3 runs on each. `healthy-memory-busy` raised a false
memory-thrashing finding on AlmaLinux 8 (3 of 20 runs): a full 64 MiB
cgroup re-reading a little cache, with under 3% stall. That is fixed (cheap
churn at the limit is not thrashing) and it passed 20 of 20 runs since.
² `systemd-failed` is skipped on CentOS 7: its systemd 219 cannot run as
PID 1 on a cgroup v2-only host. That is the host kernel, not CentOS 7, so
the scenario says so in its `skip` file and the run reports SKIP with the
reason, outside the score.

CentOS 7 and Debian 11 are end of life, so their mirrors are gone. They are
built from prepared bases in `bench/bases/`: vault.centos.org (with the
kernel.org vault copy as a fallback) plus the EPEL 7 archive, and
archive.debian.org. Packages are still signature-checked.

Bugs this matrix found, now fixed:

- nginx 1.18 on Ubuntu 22.04 logs a port conflict as
  `bind() ... failed (98: Unknown error)`, because glibc 2.32+ dropped the
  table nginx took its error text from. onduty now reads errno 98 as
  "address in use" and names the process holding the port.
- EL8's `dnf makecache --timer` was reported as a runaway process (98% CPU)
  and as a disk filling up (repo metadata at up to 17 MB/s).

**arm64** (`ARCH=arm64 bench/run.sh ...`): an arm64 build of onduty runs in
`linux/arm64` containers under qemu user emulation (register it once with
`docker run --privileged --rm tonistiigi/binfmt --install arm64`). On
debian:12, healthy, nginx-crashed, disk-full, oom-took-nginx and
ssl-expiring score 5/5. The run took 2m41s with image builds and 43s
cached, against about 1m on amd64. One `onduty diagnose` took 5.3s on
arm64 and 5.1s on amd64: the time goes to the fixed sampling windows, not to
CPU, so emulation barely shows. This checks the arm64 build and its
userland, not arm64 hardware: under qemu the kernel is still the amd64 host's.
