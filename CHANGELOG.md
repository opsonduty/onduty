# Changelog

All notable changes to onduty. Versions follow [semver](https://semver.org); release binaries are on the [releases page](https://github.com/opsonduty/onduty/releases).

## [v0.2.0] - 2026-12-13

### Added

- Any OpenAI-compatible LLM (`--provider openai`), with presets for Ollama, Azure OpenAI, OpenRouter, Gemini and Groq, and `--provider` / `--base-url` flags. Each cloud preset reads only its own key variable.
- The report says when the model is local: "LLM: local model at <host>, nothing left your network."
- Memory thrashing: memory pressure without an OOM kill, with the process taking the most major faults. A miss records what was measured in the JSON report's `debug` section.
- Cron checks for what jobs leave behind: outputs and backups that stopped or are a few bytes, errors sent to syslog, unread cron mail.
- Benchmark on older userlands (Ubuntu 22.04 and 20.04, Debian 11, AlmaLinux 8, Rocky 8, CentOS 7) and on arm64 under emulation.
- Second blind holdout set (blind-v2): 12 scenarios written by a separate AI agent that never saw onduty's code.

### Fixed

- A local model gets 10 minutes per summary; the LLM timeout is configurable (`llm.timeout`, `ONDUTY_LLM_TIMEOUT`).
- Citations written in parentheses are checked too.
- nginx's "(98: Unknown error)" (Ubuntu 22.04) is read as a port conflict.
- A distro's own housekeeping job (`dnf makecache`, `apt-daily`, `mandb` ...) is not reported as a runaway process or a disk filling up.
- Without systemd, a stopped service is reported down only on evidence it was meant to run.
- Cheap cache churn at a memory limit is not thrashing.
- OOM evidence shows only the "Killed process" line and a short container id.

## [v0.1.1] - 2026-12-11

### Changed

- High load names the busiest commands.
- Inodes exhausted names the directory with the most files.

### Fixed

- Per-process CPU is timed by each process's own two reads, sampled over 2s.

## [v0.1.0] - 2026-12-11

First release.

- `onduty diagnose`: read-only collectors with an exact-argv command allow-list, YAML playbooks, terminal, markdown and JSON reports. Every finding cites its evidence.
- Checks: disk full, disk filling fast (naming the file and its writer), inodes exhausted, OOM kills on the host or in a container, runaway CPU, high load, zombie processes, a service down with the config line that broke it, failed systemd units, port held by another process, PHP-FPM pool exhausted, MySQL out of connections, web root permissions, fail2ban banning the admin, TLS certificates expiring, DNS resolver broken, clock drift, mail queue stuck (Postfix, Exim), cron jobs failing silently, package manager lock held.
- Optional AI summary with Claude (plain net/http), secrets masked before anything is sent; `--no-llm` and `--offline`.
- "Limited visibility" section: what onduty could not see, for example when not run as root.
- `install.sh` downloads the release binary and verifies its checksum; amd64 and arm64.

[v0.2.0]: https://github.com/opsonduty/onduty/releases/tag/v0.2.0
[v0.1.1]: https://github.com/opsonduty/onduty/releases/tag/v0.1.1
[v0.1.0]: https://github.com/opsonduty/onduty/releases/tag/v0.1.0
