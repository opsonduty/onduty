# Contributing

Thanks for helping. The most useful contribution is a new failure class:
a **playbook** that detects it plus a **bench scenario** that reproduces it.
The benchmark drives development, so a playbook without a scenario will not
be merged.

### Known gaps

Two existing checks have unit tests but no bench scenario yet. They were
verified on a real host (see the README's "Tested, not promised"); a
scenario for either is a welcome contribution:

- **high-load**: the load average is host-wide, and bench containers share
  the host's kernel, so a load scenario would also load every other
  scenario running at the time.
- **oom-kill-container / oom-kill-container-removed**: onduty has to run on
  the Docker host and watch another container; the bench runs it inside
  the broken container.

Two former gaps now have scenarios: **disk-inodes-exhausted** (a tmpfs
with `nr_inodes` in `docker.flags`) and **systemd-failed**, which boots
systemd as PID 1. For that it needs `--cap-add SYS_ADMIN`,
`--security-opt apparmor=unconfined` and a private cgroup namespace, so
that systemd can write its own cgroup; nothing outside the container. It
says it is ready by touching `/tmp/onduty-ready` (systemd sends PID 1's
stdout to `/dev/null`), which the harness probes for with `docker exec`.

Before you start, read the principles in the [README](README.md#how-it-works)
and [SECURITY.md](SECURITY.md). In short: collectors are read-only, every
claim cites evidence, and `--no-llm` must still give a useful report.

## Development

Go (latest stable) and Docker.

```sh
make build                     # bin/onduty, static (CGO_ENABLED=0)
make test                      # gofmt check, go vet, go test ./...
make bench                     # all scenarios on debian:12
bin/onduty diagnose --no-llm   # playbooks only, no LLM call
bin/onduty facts               # hidden: dump raw collected facts as JSON
demo/record.sh                 # demo/onduty.gif with vhs, on the nginx-crashed scenario
```

The benchmark:

```sh
bench/run.sh                       # every scenario, one distro (default debian:12)
bench/run.sh disk-full oom-kill    # only these
DISTRO=almalinux:9 bench/run.sh    # another base image
bench/matrix.sh                    # ubuntu:24.04, debian:12, almalinux:9, rockylinux:9
AS_USER=nobody bench/matrix.sh     # onduty as a non-root user
SCEN_DIR=bench/blind bench/matrix.sh   # the blind holdout set
KEEP=1 bench/run.sh nginx-crashed  # keep the container to look inside
FORCE=1 bench/run.sh               # run even if the host disk is nearly full
PRUNE_BUILD_CACHE=1 bench/matrix.sh  # clear Docker's build cache after each distro
bench/test-setup-retry.sh          # self-tests of the harness
bench/test-diskguard.sh
```

The bench stops before it starts if the disk Docker uses is more than 80%
full or has less than 8G free: its images and containers fill the same disk,
and a filling host disk shows up as disk-filling findings in every scenario.
It prints the cleanup commands.

`bench/matrix.sh` removes each distro's `onduty-bench` images when that
distro is done (`KEEP_IMAGES=1` keeps them). Their build cache stays: about
6.5G once all four distros are cached, which makes later runs fast. On a
small disk, `PRUNE_BUILD_CACHE=1` also runs `docker builder prune -af` after
each distro. It is off by default because it clears the whole build cache of
that Docker host, other projects' included, and the next run rebuilds every
image from scratch.

Runs are parallel-safe: each gets its own container names and output
directory (`bench/out/run-<id>/`; `bench/out/latest` is the newest). The
README's tables come from `bench/matrix.sh` (root and `AS_USER=nobody`).

## Adding a playbook

A playbook turns one **fact** (a list of records gathered by a collector)
into a finding. It is plain YAML in `playbooks/`, embedded in the binary.

### 1. Make sure the facts exist

Run `bin/onduty facts` to see what is collected. If the field you need is
missing, add it to a collector in `internal/collect/` (or add a collector
and register it in `Default()` in `types.go`). Rules for collectors:

- Read files only through `env.Files` and run commands only through
  `env.Runner`. A command needs an exact-argv entry in the allow-list in
  `runner.go`, and it must be read-only. `TestReadOnlyGuard` fails the build
  on `os/exec`, file writes or signals anywhere else.
- A new path outside the existing read allow-list (`files.go`) needs a
  reason in the PR. Never read secrets (shadow, sudoers, private keys,
  `/proc/*/environ`).
- When something cannot be read (not root, missing tool), record it with
  `env.vis()` so the report lists it under "Limited visibility" instead of
  silently saying nothing.
- Attach evidence: the command or file and the lines that matter.
- Write a unit test against fake files and a fake runner (see
  `mysql_test.go` or `TestZombies` in `wave2_test.go`).

### 2. Write the YAML

```yaml
id: zombie-processes          # also the file name: playbooks/<id>.yaml
title: Zombie processes piling up (parent not reaping)
severity: warning             # critical | warning | info
fact: zombies                 # collector name
when:                         # all must hold for a record to match
  - zombies >= 5
any: []                       # optional: at least one must hold
critical_if:                  # optional: escalate to critical
  - pid_pct >= 25
order_by: -zombies            # worst record first ("-" = descending)
finding: >-                   # Go text/template over the record's fields
  {{.zombies}} zombie processes wait for their parent {{.parent}}
root_cause: >-
  The parent {{.parent}} never calls wait() on its children.
next_steps:
  - "ps -eo pid,ppid,stat,etime,cmd | awk '$3 ~ /Z/'"
```

Conditions are `field op value`, with `op` one of
`== != > >= < <= contains`. Values are numbers, `true`/`false` or quoted
strings.

Good playbooks:

- Name the root cause, not just the symptom: which process, file, job, IP.
- Give next steps a sysadmin can paste. Anything that changes the system is
  a suggestion for the human to run, never something onduty runs.
- Do not fire on a healthy box. The `healthy` scenario is exact: an extra
  finding fails it.

### 3. Unit test it

Add firing and non-firing cases to `TestPlaybooks` in
`internal/playbook/playbook_test.go`.

## Adding a bench scenario

A scenario is a container that breaks itself, in
`bench/scenarios/<name>/`:

```
Dockerfile      ARG BASE=debian:12 / FROM ${BASE}; install what you need
setup.sh        break things, then: echo ONDUTY-READY; exec sleep infinity
                (the harness watches docker logs for that line and runs
                nothing inside the container before it)
expected.yaml   what onduty must report
docker.flags    optional extra `docker run` flags
skip            optional "<distro> <reason>" lines: where the scenario
                cannot be reproduced at all (not where onduty misses it),
                reported as SKIP and left out of the score
```

The Dockerfile's package step must work on both families and on old
releases: `apt-get` on Debian/Ubuntu, else `pm=$(command -v dnf || command -v yum)`
(CentOS 7 has only yum). Check it with `EXTENDED=1 bench/matrix.sh`.

`expected.yaml`:

```yaml
# 12 zombies whose parent (queue-worker) never reaps them.
finding: zombie-processes
keywords: ["queue-worker"]   # case-insensitive; one must appear in the finding
exact: true                  # any other finding fails the scenario
```

For several findings, use `expect:` with a list of `finding` + `keywords`
entries (see `bench/score/main.go`).

Make it realistic: real log lines, noise that should not trigger anything,
and the root cause one step removed from the symptom. Break things only
inside the container.

Then run it on all four distros, as root and as a non-root user:

```sh
bench/run.sh <name>
bench/matrix.sh
AS_USER=nobody bench/matrix.sh
```

A scenario must pass on ubuntu:24.04, debian:12, almalinux:9 and
rockylinux:9 as root. As non-root it may miss things root alone can see,
but the report must say what it could not see.

Do not read or tune against `bench/blind/`: those are holdout scenarios.

## Pull requests

- Small commits with conventional messages: `feat:`, `fix:`, `test:`,
  `docs:`.
- `make test` and the benchmark pass. Put the matrix table in the PR
  description.
- Licensed under Apache-2.0 (see [LICENSE](LICENSE)); by contributing you
  agree your contribution is too.
