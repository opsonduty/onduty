# Security

onduty runs as root on production servers, so its security model is part of
the product. This page says what it guarantees and how to report a break in
that guarantee.

## Reporting a vulnerability

Please report privately via GitHub: **Security → Report a vulnerability** on
this repository (private vulnerability reporting). Do not open a public issue
for a security problem.

Include the onduty version (`onduty version`), the distro, how you ran it,
and the smallest reproduction you have. You will get an acknowledgement
within a few days. A fix and an advisory follow before details are made
public; you will be credited unless you prefer not to be.

## The read-only guarantee

In this release (Phase 1), onduty changes nothing on the machine it
diagnoses. Concretely:

- **Commands** run only from an exact-argv allow-list
  (`internal/collect/runner.go`): no shell, fixed system paths, a clean
  environment. Extra, missing or reordered arguments are rejected. Every
  allowed command is read-only (`systemctl list-units`/`is-enabled`,
  `journalctl` (kernel, a unit, or a cron job's syslog tag), `dmesg -T`, `postqueue -p`, `exim -bpc`, `chronyc -n
  tracking`, `timedatectl show`, `fail2ban-client status`, `docker ps`).
- **No other process execution.** A test fails the build if any package
  other than the runner imports `os/exec`.
- **File reads** are allow-listed by path and checked again after symlinks
  are resolved. Secrets are deny-listed and never read: `/etc/shadow`,
  `/etc/gshadow`, `/etc/sudoers*`, SSH host keys, private keys,
  `/proc/*/environ`. Two reads are narrower than a path prefix: the script
  a crontab runs is read (first 64 KiB, `#!` scripts only) just to find
  the files it writes, and is never quoted in a report, since scripts can
  hold passwords; local mailboxes (`/var/mail`, `/var/spool/mail`) are read
  for cron's own messages only, and other mail is skipped and never quoted.
- **Writes:** the only file onduty can create is the report you ask for
  with `-o`, created with mode 0600.
- **Network:** one DNS query (`. NS`, nothing about the host) to each
  nameserver in `/etc/resolv.conf`, and the LLM call if enabled. `--offline`
  turns off both: nothing leaves the box.
- **Masking:** before anything is sent to an LLM, tokens, keys, passwords,
  URL credentials and the hostname (and, by default, IPs and emails) are
  replaced with stable placeholders.

Any way to make onduty write, restart, kill or delete something, run a
command outside the allow-list, read a deny-listed file, or send an
unmasked secret to the LLM is a vulnerability. Please report it as above.

## Out of scope

- What an LLM provider does with the masked report you chose to send it.
  Use `--no-llm` or `--offline`, or a local model, if that is a concern.
- Facts an attacker who already has root can forge to mislead the report.
