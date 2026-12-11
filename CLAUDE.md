# onduty

An open-source AI agent that diagnoses and safely fixes **any Linux server**:
VPS, VMs on AWS/Azure/GCP, bare metal, cPanel/Plesk hosting.
Tagline: "A senior sysadmin on call for every Linux box."

The big AI SRE projects (K8sGPT, HolmesGPT, OpenSRE) assume Kubernetes, CI/CD
or a full observability stack. onduty targets the plain server with nothing
installed, and wins on **trust**.

## Principles (non-negotiable)

1. **Zero setup.** One static binary. No Prometheus, no agent fleet, no database.
   It collects from /proc, /sys, journald, logs, dmesg, ss, systemctl, df.
2. **Read-only by default.** Collectors run only allow-listed, read-only commands.
   No collector ever writes, restarts, kills or deletes anything.
3. **Every change is a proposal.** (Phase 2+) A fix is a diff + dry-run +
   config snapshot (git) + explicit human approval + auto-rollback on failed
   health check. Never apply silently.
4. **Secrets never leave the box unmasked.** Mask tokens, passwords, keys,
   emails and IPs (configurable) before anything is sent to an LLM.
5. **Facts first, LLM second.** Deterministic playbooks find evidence; the LLM
   explains, ranks and connects it. Every claim in a report cites the evidence
   (command + output excerpt). No evidence, no claim.
6. **Works offline-ish.** The LLM is optional and the provider is pluggable,
   plain net/http, no SDKs. Supported: Anthropic (default) and any
   OpenAI-compatible API (`openai`), with presets that only set defaults:
   `ollama`, `azure`, `openrouter`, `gemini`, `groq`. Every provider gets the
   same masked prompt, citation check, retries and refusal handling. Each
   cloud preset reads only its own key variable. A loopback or private base
   URL makes the report say "LLM: local model at <host>, nothing left your
   network" (literal addresses and `localhost` only, never through a proxy).
   `--offline` sends nothing off the box and blocks every LLM, local ones
   included.

## Stack

- Go (latest stable), single static binary, `CGO_ENABLED=0`.
- CLI with cobra. Config in `~/.config/onduty/config.yaml` + env vars.
- Playbooks are declarative YAML in `playbooks/`, embedded with `go:embed`.
- Tests: `go test ./...`. Lint: `golangci-lint`.
- Benchmark: Docker scenarios in `bench/scenarios/<name>/`.

## Layout

```
cmd/onduty/          main
internal/collect/    read-only collectors (allow-list enforced here)
internal/playbook/   YAML playbook loader + evaluator
internal/llm/        provider interface: anthropic, openai-compatible + presets
internal/mask/       secret/PII masking
internal/report/     terminal + markdown + JSON output
playbooks/           built-in playbooks (YAML)
bench/scenarios/     broken-server scenarios (Dockerfile + expected.yaml)
bench/run.sh         runs all scenarios, prints score
```

## Phase 1 — MVP (read-only)

`onduty diagnose` → collect facts → run playbooks → LLM summary → report:
"what's wrong, evidence, likely root cause, suggested next step".

First 10 playbooks:
disk full / inodes exhausted · OOM kills · high load / runaway process ·
failed systemd units · nginx/apache errors · MySQL/MariaDB down or slow ·
SSL certificate expiring · brute force / connection flood (e.g. xmlrpc.php) ·
mail queue stuck · time/NTP drift.

`onduty diagnose --no-llm` must still produce a useful report from playbooks alone.

## Benchmark (build this early, it drives development)

Each scenario: a container that reproduces one broken state + `expected.yaml`
with the root cause keywords. `bench/run.sh` runs onduty inside each and scores
found / not found. The README shows the score. Start with 5 scenarios before
writing most of the code.

## Later phases (do not build yet)

2. Fix proposals: diff, dry-run, snapshot, approval, rollback.
3. Night Watch: background mode, anomaly trigger, Telegram/Slack summary with
   Approve button.
4. Server memory: per-host incident diary + auto postmortem in markdown.
5. MCP server mode.
6. Fleet/remote over SSH (agentless).

## Git rules

- Commits are authored by Ricardo only. Do NOT add `Co-Authored-By` trailers,
  session links or any generated-by lines to commit messages or PRs.
- Small commits, conventional messages (`feat:`, `fix:`, `test:`, `docs:`).
- Never push without being asked.

## Working style

- Plan before large changes. Keep the MVP small and shippable.
- Run `go test ./...` and the benchmark after each meaningful change.
- Never run destructive commands on the host. Break things only inside
  bench containers.
