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

Most 3am pages are the same dozen problems: a disk filling up, the OOM killer taking nginx down, a typo in a config file, a certificate that quietly stopped renewing, PHP-FPM out of workers, fail2ban banning the admin. The AI SRE tools out there assume Kubernetes, an observability stack and a team. Most servers have none of that. onduty is built for those servers.

Every finding is ranked CRITICAL, WARNING or INFO, cites the exact command or log line it came from (`[E1]`, `[E2]`: no evidence, no claim), and ends with commands to confirm and fix it. onduty suggests them; it never runs them.

## Examples

Real output from the test scenarios, shortened. More on the [website](https://opsonduty.github.io/#examples).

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
```
</details>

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

### Not caught yet (v0.3)

Found by the blind holdout set, no check yet: a host name missing from `/etc/hosts`, a crashed MariaDB table, nginx out of file descriptors, nginx pointing at a PHP-FPM socket that does not exist (502), the root filesystem remounted read-only, sshd refusing a key over home directory permissions, a TLS certificate that does not cover the server name, uploads rejected by `client_max_body_size` (413), a user at its process limit.

## How it works

1. **Collect**, read-only: `/proc`, `/sys`, journald, logs and a short list of allow-listed commands (`systemctl`, `journalctl` ...).
2. **Playbooks**: deterministic checks in plain YAML. Every finding keeps its evidence, `[E1]`, `[E2]`.
3. **Mask**: passwords, tokens, keys, URL credentials and the hostname never leave the box.
4. **Explain** (optional): an LLM gives a verdict, the cause chain and up to three next steps, citing the same evidence.

**It does:** read files and run allow-listed, read-only commands; tell you what it couldn't see when not run as root; send one DNS query per configured resolver (unless `--offline`); call an LLM only when you configure one (your key, or a model you run) and only with masked data.

**It never does:** write, restart, kill or delete anything; install agents or leave a daemon running; send telemetry; send secrets to an AI provider; call a server healthy when it simply couldn't look.

Exactly what it reads and runs: allow-listed commands only, with fixed arguments and no shell (`internal/collect/runner.go`); secrets such as `/etc/shadow`, SSH host keys and `/proc/*/environ` are never read. See [SECURITY.md](SECURITY.md) for the full list. `--offline` sends nothing off the box: no DNS check and no LLM, local ones included.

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
- `--base-url` points any provider elsewhere: a self-hosted server (`--provider openai --base-url http://10.0.0.5:8000/v1`), Ollama on another machine, a gateway. Each cloud preset reads only its own key variable, so a key exported for one company is never sent to another.
- Azure: `--model` is the deployment name, and requests go to `/openai/deployments/<model>/chat/completions?api-version=2024-10-21` (`llm.api_version` to change it). A base URL ending in `/openai/v1` uses Azure's v1 API instead.
- Calls are plain HTTPS (no SDKs). 429 and 5xx answers are retried twice with backoff; a bad key or unknown model is not retried and the report says why. If the model refuses, onduty tries `llm.fallback_model` once (built in for Claude models), and otherwise reports without a summary.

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

The 3B model gets the outline right and the details loose; treat its summary as a pointer back to the findings. Bigger local models and a GPU should do better; they have not been measured here. Whatever the model writes, the findings and evidence above the summary come from the playbooks, not from the model. A local model gets 10 minutes per summary, a cloud one 3 (`llm.timeout` or `ONDUTY_LLM_TIMEOUT` to change it).

### Configuration

Defaults can live in `~/.config/onduty/config.yaml` (`llm.provider`, `llm.model`, `llm.base_url`, `llm.timeout`, `mask.ips`, `mask.emails`); keys always come from the environment, never from the file. Flags beat environment variables (`ONDUTY_LLM_PROVIDER`, `ONDUTY_LLM_MODEL`, ...), which beat the file. `--no-llm` skips the AI for one run.

## Benchmark

Every scenario is a container that breaks itself the way production servers do; onduty runs inside it with `--no-llm` and must name every root cause and nothing else. Ten of them are healthy servers full of everyday noise that must report nothing. The blind sets were written by a separate AI agent that never saw onduty's code, and are never used for tuning.

| Set | Ubuntu 24.04 | Debian 12 | AlmaLinux 9 | Rocky 9 |
|---|---|---|---|---|
| 39 scenarios, as root | 39/39 | 39/39 | 39/39 | 39/39 |
| same, as `nobody` | 34/39 | 34/39 | 35/39 | 35/39 |
| blind holdout v1 | 12/12 | 12/12 | 12/12 | 12/12 |
| blind holdout v2 | 2/11 | 2/11 | 2/11 | 2/11 |

The non-root misses are logs and files only root can read, and the report says so under "Limited visibility". The blind-v2 misses are the [not caught yet](#not-caught-yet-v03) list. Per-scenario tables, older releases (Ubuntu 20.04 to CentOS 7), arm64 and how to run it: [docs/benchmark.md](docs/benchmark.md).

## Requirements

- Linux on amd64 or arm64. The binary is static: no runtime dependencies.
- Tested on Ubuntu 24.04, Debian 12, AlmaLinux 9 and Rocky 9. AlmaLinux and Rocky are rebuilds of RHEL, so RHEL 9, Oracle Linux, CentOS Stream and CloudLinux should behave the same.
- Also run on the userland of Ubuntu 22.04 and 20.04, Debian 11, AlmaLinux 8, Rocky 8 and CentOS 7, on a recent kernel (see [docs/benchmark.md](docs/benchmark.md#older-releases-and-arm64): old kernels are covered by unit tests only).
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
