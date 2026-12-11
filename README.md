<p align="center">
  <img src="demo/onduty.gif" alt="onduty diagnosing a server where nginx will not start: it names the typo in the config file and cites the error log" width="800">
</p>

<h1 align="center">onduty</h1>

<p align="center"><b>A senior sysadmin on call for every Linux box.</b></p>

<p align="center">
  <a href="https://github.com/opsonduty/onduty/actions/workflows/ci.yml"><img src="https://github.com/opsonduty/onduty/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
  <a href="https://github.com/opsonduty/onduty/releases"><img src="https://img.shields.io/github/v/release/opsonduty/onduty" alt="release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-blue" alt="license"></a>
  <a href="https://opsonduty.github.io"><img src="https://img.shields.io/badge/site-opsonduty.github.io-F5A524" alt="site"></a>
</p>

Your server is acting up. Run one command and get **what's wrong**, **the evidence behind it**, and **what to do next**.

onduty diagnoses plain Linux servers: a VPS, a cloud VM on AWS, Azure or GCP, bare metal, a cPanel host. No Kubernetes, no Prometheus, no agents. One static binary that reads what's already on the box and tells you what a senior sysadmin would.

```sh
curl -fsSL https://raw.githubusercontent.com/opsonduty/onduty/main/install.sh | sudo sh
sudo onduty diagnose
```

No root for the install? `curl -fsSL .../install.sh | sh` puts it in `~/.local/bin`; then run `sudo ~/.local/bin/onduty diagnose`. `onduty version` prints the installed version.

## Why

Most 3am pages are the same dozen problems: a disk filling up, the OOM killer taking nginx down, a typo in a config file, a certificate that quietly stopped renewing, PHP-FPM out of workers, fail2ban banning the admin. The first 20 minutes are always the same commands and the same logs.

The AI SRE tools out there assume Kubernetes, an observability stack and a team. Most servers have none of that. onduty is built for those servers.

## What you get

Every report answers three questions:

| | |
|---|---|
| **What's wrong** | Each problem ranked CRITICAL, WARNING or INFO, with a plain title like "Service installed but not running" or "Filesystem filling up fast". |
| **Why** | Every finding cites the exact command or log line it came from, tagged `[E1]`, `[E2]`. No evidence, no claim. |
| **What next** | Concrete commands to confirm and fix it. onduty suggests them; it never runs them. |

## Examples

Real output from the test scenarios, shortened.

<details open>
<summary><b>A typo took the site down</b></summary>

```text
1. CRITICAL Service installed but not running
   nginx is installed (/usr/sbin/nginx) but not running. Last error:
   [emerg] unknown directive "locaton" in /etc/nginx/conf.d/shop.conf:4

   Next steps (suggestions; nothing was run)
   1) Validate the config: sudo nginx -t
   2) Check how it is started on this box
   3) Fix the cause, then start it

   Evidence
   [E1] /proc/*/comm: no process named nginx is running
   [E2] /var/log/nginx/error.log: [emerg] unknown directive "locaton" ...
```

On systemd hosts, the loudest journal line is the generic "Failed to start nginx.service". onduty shows nginx's own error instead.
</details>

<details>
<summary><b>Only 6% full, and in trouble anyway</b></summary>

```text
1. WARNING  Filesystem filling up fast
   /data is 6% full and growing 819K/s: at this rate its 971M free
   will be gone in about 20m13s. Largest file being written:
   /data/logs/worker-debug.log (13M, open in worker (pid 13))

   Next steps (suggestions; nothing was run)
   1) Confirm it is still growing
   2) See who writes it: sudo lsof +D /data
   3) Stop the cause first. Truncate a log that is held open with : > file, not rm
```

Disk usage is sampled three times over 5 seconds and must grow in every interval, so a one-off write burst (an `apt upgrade`, a backup) doesn't trigger it.
</details>

<details>
<summary><b>The OOM killer took nginx down</b></summary>

```text
1. CRITICAL Process killed by the OOM killer
   The OOM killer (out of memory) fired 4 time(s) in cgroup /, memory limit 64M
2. CRITICAL Service installed but not running
   nginx is installed (/usr/sbin/nginx) but not running. Last error:
   [alert] 15#15: worker process 17 exited on signal 9
```

The playbooks report both facts. With an [AI summary](#ai-summary-optional), the LLM is asked to connect them into a cause chain (memory limit, OOM killer, nginx down), citing the evidence for each link and marking any link the evidence does not prove.
</details>

<details>
<summary><b>fail2ban banned the admin</b></summary>

```text
1. CRITICAL fail2ban banned an IP that logs in successfully
   fail2ban jail sshd has banned 198.51.100.23 (since 2026-12-10 20:20:24),
   an address that logged in successfully as deploy after 3 failed attempt(s)

   Next steps (suggestions; nothing was run)
   1) Confirm: sudo fail2ban-client status sshd
   2) Unban it: sudo fail2ban-client set sshd unbanip 198.51.100.23
   3) Add trusted admin addresses to ignoreip
```
</details>

More examples on the [website](https://opsonduty.github.io/#examples).

## When to use it

| Moment | Command |
|---|---|
| Paged at 3am | `sudo onduty diagnose` |
| Inherited an undocumented server | `sudo onduty diagnose -f markdown -o health.md` |
| After a deploy, upgrade or reboot | `sudo onduty diagnose --no-llm` |
| Nightly health check (root's crontab) | `/usr/local/bin/onduty diagnose --no-llm -f json -o /var/log/onduty.json` |
| Attaching a report to a support ticket | `sudo onduty diagnose -f markdown` |
| Nothing may leave the machine | `sudo onduty diagnose --offline` |

## What it checks

| Area | Problems |
|---|---|
| Disk and storage | disk full, disk filling fast (with the file and process writing it), inodes exhausted |
| Memory and CPU | OOM kills on the host or inside a container, runaway CPU, high load, zombie processes |
| Services and web | service down with the config line that broke it, failed systemd units, port held by another process, PHP-FPM pool exhausted, MySQL out of connections, web root permissions causing 403s |
| Security and access | fail2ban banning the admin, TLS certificates expiring or expired |
| Network and time | DNS resolver broken, clock drift, mail queue stuck (Postfix, Exim) |
| Jobs and packages | cron jobs failing silently, package manager lock held by a stuck process |

Playbooks are plain YAML. See [CONTRIBUTING.md](CONTRIBUTING.md) to add one.

## How it works

```text
  broken server
       |
       v
  +-----------+   read-only: /proc, /sys, journald, logs,
  |  collect  |   allow-listed commands (systemctl, journalctl ...)
  +-----+-----+
        v
  +-----------+   deterministic checks, every finding
  | playbooks |   keeps its evidence [E1], [E2]
  +-----+-----+
        v
  +-----------+   passwords, tokens, keys, URL credentials
  |   mask    |   and the hostname never leave the box
  +-----+-----+
        v
  +-----------+   optional: verdict, cause chain,
  |  explain  |   up to three next steps
  +-----------+
```

**It does:** read files and run allow-listed, read-only commands; tell you what it couldn't see when not run as root; send one DNS query per configured resolver (unless `--offline`); call an LLM only with your own key and only with masked data.

**It never does:** write, restart, kill or delete anything; install agents or leave a daemon running; send telemetry; send secrets to an AI provider; call a server healthy when it simply couldn't look.

### What onduty touches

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

## AI summary (optional)

The playbook report is complete on its own. With an API key, onduty also asks an LLM to connect the findings and explain them in plain words.

```sh
export ANTHROPIC_API_KEY=sk-ant-...
sudo -E onduty diagnose
```

| Option | Use it when |
|---|---|
| default (Claude Sonnet) | Most runs: fast, inexpensive, good at connecting a few findings |
| `--model claude-opus-5-5` | A box with many findings, or you want the deepest reasoning |
| `ONDUTY_LLM_MODEL=...` | Set the model once for every run on that machine |
| `ANTHROPIC_BASE_URL=...` | Route requests through your company's AI gateway or proxy |
| `--no-llm` | Skip the AI for one run |
| `--offline` | No AI and no network at all |

Defaults can live in `~/.config/onduty/config.yaml`; the key always comes from the environment.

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

## Tested, not promised

29 scenarios, each a container that breaks itself the way production servers do, run on Ubuntu 24.04, Debian 12, AlmaLinux 9 and Rocky 9. Every playbook has unit tests, and a new playbook needs a scenario ([CONTRIBUTING.md](CONTRIBUTING.md)). Four existing checks have none yet and are listed there as known gaps: high load, failed systemd units, OOM kills inside other containers, inodes exhausted. Six scenarios are **healthy servers full of everyday noise** (old errors in logs, bot traffic, Docker DNS, weekly cron jobs, write bursts) that must report nothing.

A separate **blind set**, written apart and never used for tuning, keeps the score honest. Its misses are listed below, not hidden.

The checks were also run on a real Ubuntu 24.04 VM (systemd, Docker host), not a container, before v0.1.1: a unit whose `ExecStart=/bin/false` failed, load from six `yes` processes on two CPUs, a tmpfs out of inodes, a tmpfs filling at about 1 MB/s, and nginx under systemd serving a self-signed certificate valid for 3 days were each reported, with the failed unit, the busiest command, the directory full of files, the file and its writer, and the certificate named. `--offline` was checked with tcpdump on every interface: 0 packets from onduty. Masking was checked by pointing `ANTHROPIC_BASE_URL` at a local fake API and running a process whose command line held a password and a token: neither appeared in the request onduty sent.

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

## Requirements

- Linux on amd64 or arm64. The binary is static: no runtime dependencies.
- Tested on Ubuntu 24.04, Debian 12, AlmaLinux 9 and Rocky 9. AlmaLinux and Rocky are rebuilds of RHEL, so RHEL 9, Oracle Linux, CentOS Stream and CloudLinux should behave the same.
- Root is recommended for full visibility. Without it, onduty still runs and lists what it couldn't read.

## Uninstall

```sh
sudo rm /usr/local/bin/onduty     # installed with curl ... | sudo sh
rm ~/.local/bin/onduty            # installed as a normal user
```

onduty leaves nothing else behind: no service, no cache, no state. The only other files are the ones you created yourself: `~/.config/onduty/config.yaml` if you wrote one, and reports saved with `-o`.

## Roadmap

- **Safe fixes:** every fix as a diff, with dry-run, a config snapshot, your approval and automatic rollback.
- **More LLM providers:** OpenAI-compatible APIs, including local models through Ollama.
- **Night Watch:** run in the background and send a summary with an Approve button.
- **Fleet:** many servers over SSH, per-host history and postmortems.

## Contributing

Bug reports with the output of `onduty diagnose -f markdown` are the most useful contribution. To add a check, see [CONTRIBUTING.md](CONTRIBUTING.md): every playbook comes with a scenario that runs in the benchmark on all four distros.

Security issues: see [SECURITY.md](SECURITY.md).

## License

Apache-2.0.

---

<sub>onduty is free and always will be. If you'd rather have a human on call for your servers too, see [Ops on Duty](https://opsonduty.github.io/#oncall).</sub>
