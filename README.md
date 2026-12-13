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
| Memory and CPU | OOM kills on the host or inside a container, memory thrashing without an OOM kill (with the process taking the most major faults), runaway CPU, high load, zombie processes |
| Services and web | service down with the config line that broke it, failed systemd units, port held by another process, PHP-FPM pool exhausted, MySQL out of connections, web root permissions causing 403s |
| Security and access | fail2ban banning the admin, TLS certificates expiring or expired |
| Network and time | DNS resolver broken, clock drift, mail queue stuck (Postfix, Exim) |
| Jobs and packages | cron jobs failing silently: errors in their log, a missing command, backups that stopped or are a few bytes, errors sent to syslog, unread cron mail piling up; package manager lock held by a stuck process |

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

**It does:** read files and run allow-listed, read-only commands; tell you what it couldn't see when not run as root; send one DNS query per configured resolver (unless `--offline`); call an LLM only when you configure one (your key, or a model you run) and only with masked data.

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
- **The LLM call** (only with a configured provider, and without `--no-llm`
  or `--offline`) sends the masked report to that provider, or to a model
  on your own machine or network (see [Local or cloud](#local-or-cloud)). For
  nothing at all to leave the box, use `--offline`: it implies `--no-llm`
  and prints a note saying so.

## AI summary (optional)

The playbook report is complete on its own. With an LLM, onduty also asks a model to connect the findings and explain them in plain words. Any provider gets the same masked report, the same instructions and the same checks: every claim must cite evidence, and a citation to evidence that does not exist is flagged in the report.

```sh
export ANTHROPIC_API_KEY=sk-ant-...
sudo -E onduty diagnose                                    # Claude Sonnet (default)

sudo onduty diagnose --provider ollama --model qwen2.5:7b  # a model on this machine
```

### Providers

| `--provider` | Talks to | Key from | Default base URL |
|---|---|---|---|
| `anthropic` (default) | Claude Messages API | `ANTHROPIC_API_KEY` | `https://api.anthropic.com` (or `ANTHROPIC_BASE_URL`) |
| `openai` | any OpenAI-compatible API: OpenAI, vLLM, LM Studio, llama.cpp, LiteLLM, a company gateway | `OPENAI_API_KEY`, optional off api.openai.com | `https://api.openai.com/v1` |
| `ollama` | Ollama | none | `http://localhost:11434/v1` |
| `azure` | Azure OpenAI | `AZURE_OPENAI_API_KEY` (sent as `api-key`) | none: `--base-url https://<resource>.openai.azure.com` |
| `openrouter` | OpenRouter | `OPENROUTER_API_KEY` | `https://openrouter.ai/api/v1` |
| `gemini` | Gemini's OpenAI-compatible endpoint | `GEMINI_API_KEY` | `https://generativelanguage.googleapis.com/v1beta/openai` |
| `groq` | Groq | `GROQ_API_KEY` | `https://api.groq.com/openai/v1` |

- `--model` is required for every provider except `anthropic` (default `claude-sonnet-5-5`). Model names change often; take one from the provider's model list (`ollama list` for Ollama).
- `--base-url` points any provider elsewhere: a self-hosted server (`--provider openai --base-url http://10.0.0.5:8000/v1`), Ollama on another machine, a gateway.
- Each cloud preset reads only its own key variable, so a key exported for one company is never sent to another.
- Azure: `--model` is the deployment name, and requests go to `/openai/deployments/<model>/chat/completions?api-version=2024-10-21` (`llm.api_version` to change it). A base URL ending in `/openai/v1` uses Azure's v1 API instead.
- Calls are plain HTTPS (no SDKs). 429 and 5xx answers are retried twice with backoff; a bad key or unknown model is not retried and the report says why. If the model refuses, onduty tries `llm.fallback_model` once (built in for Claude models), and otherwise reports without a summary.

### Which to choose

| You want | Use |
|---|---|
| The best explanation, little setup | `anthropic` (default). Sonnet is fast and good at tying a few findings into one cause chain; `--model claude-opus-5-5` for a box with many findings. |
| Your company already pays for one cloud | its preset (`azure`, `gemini`, `openai`), or `openai` with `--base-url` for your gateway |
| Many models behind one key | `openrouter` |
| Nothing leaves your network | `ollama`, or `openai` pointed at your own server. Use the biggest model your hardware runs well. |
| Nothing leaves the box at all | `--offline` (no LLM of any kind) |

### Local or cloud

A local model keeps the report on your machine or network: when the base URL is `localhost` or a loopback or private address (127/8, ::1, 10/8, 172.16/12, 192.168/16, fc00::/7), the report says `LLM: local model at <host>, nothing left your network.` onduty does not resolve host names to decide this, and it does not make the claim when the request would go through a proxy.

The trade-off is quality and speed. Both models below got the same masked report from the `oom-took-nginx` scenario (nginx down after OOM kills under a 64M limit; evidence E1 to E3):

| | Claude Sonnet 5.5 (cloud) | qwen2.5:3b (Ollama, 2 CPUs, no GPU) |
|---|---|---|
| Time for the summary | about 5 s | 25 to 35 s once loaded; over 3 min on the first call |
| Cause chain | 64M limit hit -> OOM kills -> nginx workers killed -> nginx down, each link cited | OOM kill -> nginx exited on signal 9, cited |
| Unproven link | marked "(possibly)", with what would confirm it (dmesg unreadable, so the victims' names are unknown) | not marked |
| Numbers | quoted from the evidence (605 times at the limit, 6 kills) | none |
| Next steps | commands tied to the evidence; "check memory before restarting nginx" | generic ("restart nginx", "check `free -m`") |
| Citations | all valid | valid in the final run; an earlier run cited a nonexistent E4 and a cgroup v1 file that is not in the evidence |

The 3B model gets the outline right and the details loose; treat its summary as a pointer back to the findings. Bigger local models and a GPU should do better; they have not been measured here. The report flags citations to evidence that does not exist, in brackets or parentheses. Whatever the model writes, the findings and evidence above the summary come from the playbooks, not from the model.

A local model gets 10 minutes per summary, a cloud one 3 (`llm.timeout` or `ONDUTY_LLM_TIMEOUT`, e.g. `15m`, to change it).

`--offline` blocks every LLM, local ones included: it promises that onduty sends nothing over the network, and a call to a model on the same LAN is still a network call. For a local model, leave `--offline` off.

### Configuration

Defaults can live in `~/.config/onduty/config.yaml`; keys always come from the environment, never from the file.

```yaml
llm:
  provider: anthropic        # or openai, ollama, azure, openrouter, gemini, groq
  model: claude-sonnet-5-5   # required for providers other than anthropic
  max_tokens: 16000
  base_url: https://api.anthropic.com   # default per provider
  # api_version: 2024-10-21  # azure only
  # fallback_model: ...      # tried once if the model refuses
  # timeout: 5m              # default 3m, or 10m for a local model
mask:
  ips: true      # secrets are always masked; IPs and emails are optional
  emails: true
```

Flags beat environment variables, which beat the file: `--provider`, `--model`, `--base-url`; `ONDUTY_LLM_PROVIDER`, `ONDUTY_LLM_MODEL`, `ONDUTY_LLM_BASE_URL`, `ONDUTY_LLM_MAX_TOKENS`, `ONDUTY_LLM_TIMEOUT`, `ONDUTY_MASK_IPS`, `ONDUTY_MASK_EMAILS`. Choosing a different provider with a flag or variable drops the model and base URL the file set for the other one, so `--provider ollama` never sends Ollama a Claude model name or the report to an Anthropic gateway.

| Also | Use it when |
|---|---|
| `--no-llm` | Skip the AI for one run |
| `--offline` | No AI and no network at all |

## Tested, not promised

39 scenarios, each a container that breaks itself the way production servers do, run on Ubuntu 24.04, Debian 12, AlmaLinux 9 and Rocky 9. Every playbook has unit tests, and a new playbook needs a scenario ([CONTRIBUTING.md](CONTRIBUTING.md)). Two existing checks have none yet and are listed there as known gaps: high load, and OOM kills inside other containers. Nine scenarios are **healthy servers full of everyday noise** (old errors in logs, bot traffic, Docker DNS, weekly cron jobs, backups and cleanup jobs, write bursts, a busy box under its memory limit, a web server disabled on purpose) that must report nothing.

Two separate **blind sets**, written apart and never used for tuning, keep the score honest. Their misses are listed below, not hidden.

The checks were also run on a real Ubuntu 24.04 VM (systemd, Docker host), not a container, before v0.1.1: a unit whose `ExecStart=/bin/false` failed, load from six `yes` processes on two CPUs, a tmpfs out of inodes, a tmpfs filling at about 1 MB/s, and nginx under systemd serving a self-signed certificate valid for 3 days were each reported, with the failed unit, the busiest command, the directory full of files, the file and its writer, and the certificate named. `--offline` was checked with tcpdump on every interface: 0 packets from onduty. Masking was checked by pointing `ANTHROPIC_BASE_URL` at a local fake API and running a process whose command line held a password and a token: neither appeared in the request onduty sent.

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

**Memory thrashing, measured on repeat.** The memory-thrashing scenario was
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

### Blind holdout v1: 12/12 on all four distros

`bench/blind/` holds 12 scenarios written by someone who had not read
onduty's playbooks or code, only the public spec. onduty is never tuned
against them, so they measure how well it generalises to breakages it was
not built for. A scenario that gets fixed is "burned": it moves to
`bench/scenarios/` as `blind-burned-*` and no longer counts (3 so far).

| | ubuntu:24.04 | debian:12 | almalinux:9 | rockylinux:9 |
|---|---|---|---|---|
| **blind score** | **12/12** | **12/12** | **12/12** | **12/12** |

Run it with `SCEN_DIR=bench/blind bench/matrix.sh`.

### Blind holdout v2: 2/11 on all four distros

`bench/blind-v2/` holds 12 scenarios (9 broken, 3 healthy) written by a
clean-room agent that never saw onduty's code or playbooks. One, a healthy
server with Apache disabled on purpose, caught a false positive (a stopped
service was reported down from weeks-old errors); that is fixed and the
scenario is burned, so 11 count.

| | ubuntu:24.04 | debian:12 | almalinux:9 | rockylinux:9 |
|---|---|---|---|---|
| **blind-v2 score** | **2/11** | **2/11** | **2/11** | **2/11** |

Both healthy servers pass (no false positives). None of the 9 breakages is
found: onduty has no check for them yet. They are the known gaps below.

Run it with `SCEN_DIR=bench/blind-v2 bench/matrix.sh`.

### Known gaps for v0.3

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

### Older releases and arm64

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

`bench/run.sh` runs one distro (`DISTRO=almalinux:9`), `bench/matrix.sh` all of
them. Needs Docker. Runs are parallel-safe: each gets its own container names
and output directory (`bench/out/run-<id>/`; `bench/out/latest` is the newest).

## Requirements

- Linux on amd64 or arm64. The binary is static: no runtime dependencies.
- Tested on Ubuntu 24.04, Debian 12, AlmaLinux 9 and Rocky 9. AlmaLinux and Rocky are rebuilds of RHEL, so RHEL 9, Oracle Linux, CentOS Stream and CloudLinux should behave the same.
- Also run on the userland of Ubuntu 22.04 and 20.04, Debian 11, AlmaLinux 8, Rocky 8 and CentOS 7, on a recent kernel (see [Older releases and arm64](#older-releases-and-arm64): old kernels are covered by unit tests only).
- Root is recommended for full visibility. Without it, onduty still runs and lists what it couldn't read.

## Uninstall

```sh
sudo rm /usr/local/bin/onduty     # installed with curl ... | sudo sh
rm ~/.local/bin/onduty            # installed as a normal user
```

onduty leaves nothing else behind: no service, no cache, no state. The only other files are the ones you created yourself: `~/.config/onduty/config.yaml` if you wrote one, and reports saved with `-o`.

## Roadmap

- **Safe fixes:** every fix as a diff, with dry-run, a config snapshot, your approval and automatic rollback.
- **Night Watch:** run in the background and send a summary with an Approve button.
- **Fleet:** many servers over SSH, per-host history and postmortems.

## Contributing

Bug reports with the output of `onduty diagnose -f markdown` are the most useful contribution. To add a check, see [CONTRIBUTING.md](CONTRIBUTING.md): every playbook comes with a scenario that runs in the benchmark on all four distros.

Security issues: see [SECURITY.md](SECURITY.md).

## License

Apache-2.0.

---

<sub>onduty is free and always will be. If you'd rather have a human on call for your servers too, see [Ops on Duty](https://opsonduty.github.io/#oncall).</sub>
