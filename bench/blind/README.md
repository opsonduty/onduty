# Blind holdout scenarios

12 active scenarios live here. 15 were written; 3 are burned: once onduty was
fixed against them they stopped being holdout and moved to `bench/scenarios/`
as `blind-burned-*` (mysql-too-many-connections, php-fpm-exhausted,
port-conflict).

Written without reading `playbooks/`, `internal/`, `cmd/` or any existing
`expected.yaml`. Finding ids come from the public spec (CLAUDE.md's playbook
list and the scorer's documented ids); new failure classes use descriptive
ids. Do not tune onduty against these: they measure generalisation.

    SCEN_DIR=bench/blind bench/matrix.sh

Each `expected.yaml` may list one finding id several times: every entry must
then match one of its keywords, so a pass needs symptom AND root cause.

Bench limits: the host has no swap and containers share the host clock, so
`memory-thrashing` is cgroup memory pressure without swap, and
`clock-drift-tls` shows an unsynchronised chronyd plus the TLS errors a
drifted clock causes, without moving the real clock.
