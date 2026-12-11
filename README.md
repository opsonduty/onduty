# onduty

[![ci](https://github.com/opsonduty/onduty/actions/workflows/ci.yml/badge.svg)](https://github.com/opsonduty/onduty/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/opsonduty/onduty)](https://github.com/opsonduty/onduty/releases)
[![license](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

**A senior sysadmin on call for every Linux box.**

![onduty diagnosing a server where nginx will not start: it names the typo in the config file and cites the error log](demo/onduty.gif)

onduty diagnoses a plain Linux server (VPS, cloud VM, bare metal, cPanel/Plesk
host) with nothing installed: one static binary, no agents, no database, no
observability stack. It collects facts read-only, runs deterministic playbooks,
and reports what is wrong with evidence for every claim. An LLM can optionally
explain and connect the findings; it never sees unmasked secrets.

```
$ onduty diagnose --no-llm
onduty  web1
Debian GNU/Linux 12 · kernel 6.1.0 · up 3d4h · 2 CPUs

1 problem found: 1 critical, 0 warning, 0 info.

1. CRITICAL Service installed but not running
   nginx is installed (/usr/sbin/nginx) but not running. Last error:
   [emerg] unknown directive "locaton" in /etc/nginx/conf.d/shop.conf:4
   ...
```

## Benchmark

Each scenario in `bench/scenarios/` is a container that breaks itself (or, for
`healthy`, doesn't); onduty runs inside it with `--no-llm` and must name every
root cause and nothing else (`exact: true`: an extra finding is a failure).
The six `healthy-*` scenarios are working servers with noise that looks
like trouble (weeks-old errors, bot traffic, Docker's 127.0.0.11 resolver,
weekly and monthly cron jobs, a non-root run, a one-off write burst like an
apt upgrade or a backup): onduty must report nothing.

**As root:**

| scenario | ubuntu:24.04 | debian:12 | almalinux:9 | rockylinux:9 |
|---|---|---|---|---|
| blind-burned-mysql-too-many-connections | ✅ | ✅ | ✅ | ✅ |
| blind-burned-php-fpm-exhausted | ✅ | ✅ | ✅ | ✅ |
| blind-burned-port-conflict | ✅ | ✅ | ✅ | ✅ |
| cron-silent-failure | ✅ | ✅ | ✅ | ✅ |
| disk-filling | ✅ | ✅ | ✅ | ✅ |
| disk-full-cert-expiring | ✅ | ✅ | ✅ | ✅ |
| disk-full | ✅ | ✅ | ✅ | ✅ |
| dns-resolver-broken | ✅ | ✅ | ✅ | ✅ |
| fail2ban-banning-admin | ✅ | ✅ | ✅ | ✅ |
| healthy-bot-traffic | ✅ | ✅ | ✅ | ✅ |
| healthy-cron-schedules | ✅ | ✅ | ✅ | ✅ |
| healthy-docker-dns | ✅ | ✅ | ✅ | ✅ |
| healthy-non-root | ✅ | ✅ | ✅ | ✅ |
| healthy-old-errors | ✅ | ✅ | ✅ | ✅ |
| healthy-write-burst | ✅ | ✅ | ✅ | ✅ |
| healthy | ✅ | ✅ | ✅ | ✅ |
| mail-queue-stuck | ✅ | ✅ | ✅ | ✅ |
| mysql-too-many-connections | ✅ | ✅ | ✅ | ✅ |
| nginx-crashed | ✅ | ✅ | ✅ | ✅ |
| oom-kill | ✅ | ✅ | ✅ | ✅ |
| oom-took-nginx | ✅ | ✅ | ✅ | ✅ |
| php-fpm-pool-exhausted | ✅ | ✅ | ✅ | ✅ |
| pkg-manager-lock-stuck | ✅ | ✅ | ✅ | ✅ |
| port-conflict | ✅ | ✅ | ✅ | ✅ |
| runaway-cpu | ✅ | ✅ | ✅ | ✅ |
| ssl-expiring | ✅ | ✅ | ✅ | ✅ |
| time-drift | ✅ | ✅ | ✅ | ✅ |
| webroot-permissions | ✅ | ✅ | ✅ | ✅ |
| zombie-processes | ✅ | ✅ | ✅ | ✅ |
| **score** | **29/29** | **29/29** | **29/29** | **29/29** |

**As `nobody`** (`AS_USER=nobody bench/matrix.sh`):

| scenario | ubuntu:24.04 | debian:12 | almalinux:9 | rockylinux:9 |
|---|---|---|---|---|
| blind-burned-mysql-too-many-connections | ✅ | ✅ | ✅ | ✅ |
| blind-burned-php-fpm-exhausted | ❌ | ❌ | ❌ | ❌ |
| blind-burned-port-conflict | ❌ | ❌ | ❌ | ❌ |
| cron-silent-failure | ✅ | ✅ | ✅ | ✅ |
| disk-filling | ✅ | ✅ | ✅ | ✅ |
| disk-full-cert-expiring | ✅ | ✅ | ✅ | ✅ |
| disk-full | ✅ | ✅ | ✅ | ✅ |
| dns-resolver-broken | ✅ | ✅ | ✅ | ✅ |
| fail2ban-banning-admin | ✅ | ✅ | ✅ | ✅ |
| healthy-bot-traffic | ✅ | ✅ | ✅ | ✅ |
| healthy-cron-schedules | ✅ | ✅ | ✅ | ✅ |
| healthy-docker-dns | ✅ | ✅ | ✅ | ✅ |
| healthy-non-root | ✅ | ✅ | ✅ | ✅ |
| healthy-old-errors | ✅ | ✅ | ✅ | ✅ |
| healthy-write-burst | ✅ | ✅ | ✅ | ✅ |
| healthy | ✅ | ✅ | ✅ | ✅ |
| mail-queue-stuck | ✅ | ✅ | ✅ | ✅ |
| mysql-too-many-connections | ✅ | ✅ | ✅ | ✅ |
| nginx-crashed | ❌ | ❌ | ✅ | ✅ |
| oom-kill | ✅ | ✅ | ✅ | ✅ |
| oom-took-nginx | ✅ | ✅ | ✅ | ✅ |
| php-fpm-pool-exhausted | ✅ | ✅ | ✅ | ✅ |
| pkg-manager-lock-stuck | ✅ | ✅ | ✅ | ✅ |
| port-conflict | ❌ | ❌ | ❌ | ❌ |
| runaway-cpu | ✅ | ✅ | ✅ | ✅ |
| ssl-expiring | ✅ | ✅ | ✅ | ✅ |
| time-drift | ✅ | ✅ | ✅ | ✅ |
| webroot-permissions | ✅ | ✅ | ✅ | ✅ |
| zombie-processes | ✅ | ✅ | ✅ | ✅ |
| **score** | **25/29** | **25/29** | **26/29** | **26/29** |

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

As non-root the kernel log is also unavailable (`dmesg` is restricted), so
OOM kills are found through cgroup counters, without process names.

Both tables are from the same code, with no reruns: every cell is the
first result. A scenario tells the harness it is ready by printing a line
to its log, so nothing runs inside the container before onduty does (the
earlier `docker exec` readiness probe could tip the 64 MiB OOM scenarios
over before onduty ran).

### Blind holdout: 10/12 on 4 distros

`bench/blind/` holds 12 scenarios written by someone who had not read
onduty's playbooks or code, only the public spec. onduty is never tuned
against them, so they measure how well it generalises to breakages it was
not built for. A scenario that gets fixed is "burned": it moves to
`bench/scenarios/` as `blind-burned-*` and no longer counts (3 so far).

| | ubuntu:24.04 | debian:12 | almalinux:9 | rockylinux:9 |
|---|---|---|---|---|
| **blind score** | **10/12** | **10/12** | **10/12** | **10/12** |

Misses (same on all four distros):

- **memory-thrashing**: a process thrashing under its cgroup memory limit.
  onduty has no memory-pressure check yet (only OOM kills).
- **cron-backup-silent**: a database backup cron job (`db-backup`) failing
  silently. onduty reports neither the job nor the cause (mysqldump).

Run it with `SCEN_DIR=bench/blind bench/matrix.sh`.

`bench/run.sh` runs one distro (`DISTRO=almalinux:9`), `bench/matrix.sh` all of
them. Needs Docker. Runs are parallel-safe: each gets its own container names
and output directory (`bench/out/run-<id>/`; `bench/out/latest` is the newest).

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/opsonduty/onduty/main/install.sh | sh
```

Downloads the static binary for your CPU (linux amd64 or arm64) from the
latest release, verifies its SHA-256 against the release's `checksums.txt`
and installs it to `~/.local/bin`. No root needed. Pin a version with
`ONDUTY_VERSION=v0.1.0`, choose the directory with `ONDUTY_INSTALL_DIR`.
Prefer to read it first? Download `install.sh`, read it, then run it. Or
build from source with `make build`.

## Usage

```sh
make build                                 # bin/onduty, static, CGO_ENABLED=0
bin/onduty diagnose --no-llm               # playbooks only, no LLM call
bin/onduty diagnose --offline              # nothing leaves the box: no DNS queries, no LLM
bin/onduty diagnose -f markdown -o report.md
ANTHROPIC_API_KEY=... bin/onduty diagnose  # adds an evidence-cited summary
```

Formats: `terminal` (default), `markdown`, `json`.

Config: `~/.config/onduty/config.yaml` (all optional)

```yaml
llm:
  provider: anthropic
  model: claude-sonnet-5-5   # or pass --model
  max_tokens: 16000
  base_url: https://api.anthropic.com   # or ANTHROPIC_BASE_URL (gateways/proxies)
mask:
  ips: true      # secrets are always masked; IPs and emails are optional
  emails: true
```

Environment overrides: `ONDUTY_LLM_MODEL`, `ONDUTY_LLM_MAX_TOKENS`,
`ONDUTY_MASK_IPS`, `ONDUTY_MASK_EMAILS`. The API key is read only from
`ANTHROPIC_API_KEY`, never from the config file.

## Trust model

- **Read-only.** Every command goes through an exact-argv allow-list
  (`internal/collect/runner.go`) and runs without a shell, from fixed system
  paths, with a clean environment. File reads are allow-listed by path, checked
  again after symlinks are resolved, and secrets such as `/etc/shadow`,
  `/proc/*/environ` and private keys are deny-listed. A test fails the build if
  any other package imports `os/exec`. Two checks look wider, without reading
  content: a bounded, single-filesystem metadata walk (names, sizes, times) to
  name the file filling a disk and to count mail queue files, and one DNS
  query (`. NS`, nothing about the host) to each configured nameserver
  (skipped with `--offline`, which also turns off the LLM call). See [What onduty touches](#what-onduty-touches).
- **Facts first.** Playbooks (`playbooks/*.yaml`) find the problems. Every
  finding carries numbered evidence (command or file plus an excerpt).
- **Masked.** Before anything goes to an LLM: tokens, keys, passwords, URL
  credentials, the hostname and (optionally) IPs and emails are replaced with
  stable placeholders.
- **Optional LLM.** Without a key, or with `--no-llm` or `--offline`, the
  report is complete.
- **Works on minimal boxes.** If the system has no CA certificates, onduty
  falls back to a bundled copy of Mozilla's root CAs for the LLM call; a
  system CA store always takes precedence.

## What onduty touches

Everything below is read-only. onduty never writes, restarts, kills or deletes
anything; the only file it can create is the report you ask for with `-o`.

- **Reads** files under `/proc`, `/sys/fs/cgroup`, `/etc`, `/var/log`,
  PHP-FPM config under `/usr/local/etc`, the file `/etc/resolv.conf` links
  to under `/run` (systemd-resolved, NetworkManager, resolvconf), the utmp
  file (`/run/utmp`: who is logged in), user crontabs (`/var/spool/cron`)
  and package-manager lock state (`/var/lib/dpkg/updates`, dnf/yum lock pid
  files). Secrets are never read:
  `/etc/shadow`, `/etc/sudoers*`, SSH host keys, `/proc/*/environ`, private
  keys.
- **Looks at metadata only** (names, sizes, owners, modes, times; never
  content) to name the file filling a disk, count mail queue files, and
  check web document root permissions, cron job commands and output files,
  and package lock files.
- **Runs** only these commands, with these exact arguments, without a shell:
  `systemctl list-units --type=service --state=failed ...`,
  `systemctl is-enabled <unit>`, `journalctl -k ...`, `journalctl -u <unit> ...`,
  `dmesg -T`, `postqueue -p`, `exim -bpc`, `chronyc -n tracking`,
  `timedatectl show`, `fail2ban-client status [<jail>]`,
  `docker ps -a --no-trunc --format ...`
  (`internal/collect/runner.go`). chronyc, fail2ban-client and docker only
  talk to their local daemon; docker ps runs only to name a container whose
  processes the OOM killer killed.
- **Sends packets off the box** in one place: one DNS query (`. NS`, nothing
  about the host) to each nameserver in `/etc/resolv.conf`, to tell a dead
  resolver from a working one. `--offline` skips it; local resolver checks
  (missing `resolv.conf`, local resolver not running) still run, and the
  report lists what was not checked under "Limited visibility".
- **The LLM call** (only with an API key, and without `--no-llm` or
  `--offline`) sends the masked report to the configured provider. For
  nothing at all to leave the box, use `--offline`: it implies `--no-llm`
  and prints a note saying so.

## Playbooks

disk-full · disk-filling (fast growth below the threshold, names the growing
file and its writer) · oom-kill · oom-kill-container (kills at a
container's own memory limit on a Docker host, one line per container) ·
oom-kill-container-removed (the same for a container since removed: info) · runaway-cpu · high-load · service-down
(nginx, apache, mysql; names the process holding the port on "Address already
in use") · ssl-expiring · systemd-failed · mysql-too-many-connections ·
php-fpm-pool-exhausted (names the slow scripts) · mail-queue-stuck (postfix,
exim) · dns-resolver-broken · fail2ban-banning-admin (a banned IP that also
logs in successfully) · cron-silent-failure (errors in a job's output log,
output not updated, missing/non-executable command, scripts run-parts skips,
MAILTO bounces, cron discarding output) · pkg-manager-lock-stuck (apt/dpkg/rpm
/dnf lock held by a stopped or old process) · webroot-permissions (docroot not
readable by the web server user, "Permission denied" and 403s) ·
zombie-processes (names the parent not reaping) · time-drift (time daemon not
synchronised, clock offset, "certificate not yet valid")

## Development

```sh
make test    # gofmt check, go vet, go test ./...
make bench   # benchmark scenarios
bin/onduty facts   # hidden: dump raw collected facts as JSON
demo/record.sh     # demo/onduty.gif with vhs, on the nginx-crashed scenario
```

See [CONTRIBUTING.md](CONTRIBUTING.md) to add a playbook and scenario, and
[SECURITY.md](SECURITY.md) to report a vulnerability.

## License

Apache-2.0. See [LICENSE](LICENSE).
