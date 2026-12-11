package collect

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type cronJob struct {
	source, user, schedule, command string
	interval                        time.Duration // 0: unknown or @reboot
	output                          string        // first file stdout is redirected to ("" or /dev/null: none)
	mailto                          string
	artifacts                       []string // files (globs) the job writes, e.g. /backup/db-*.sql.gz
	tags                            []string // syslog identifiers it logs under (logger -t)
}

var (
	cronEnvRe      = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$`)
	cronRedirectRe = regexp.MustCompile(`(?:^|[\s;&|])(?:1|&)?>>?\s*([^\s;&|>]+)`)
	// Lines that say a job failed, in its own output log.
	cronJobErrRe = regexp.MustCompile(`(?i)\b(error|failed|failure|fatal|denied|cannot|can't|unable to|no such file|not found|exception|traceback|segmentation fault|killed|exit (code|status):? [1-9]|refused|timed out|no space left)\b`)
	// What cron itself logs when a job's result is lost or the job cannot run.
	cronDaemonRe = regexp.MustCompile(`(?i)\bCROND?\[\d+\]: .*(No MTA installed, discarding output|\(CRON\) error|(?-i:ERROR)|MAIL .*(status|fail)|mailed .* but got status|BAD FILE MODE|WRONG FILE OWNER|ORPHAN|Permission denied|CMDOUT \(.*(error|fail|denied|not found|No such file))`)
	// Bounced or deferred mail, with the recipient (postfix; exim "**" lines).
	mailBounceRe = regexp.MustCompile(`(?i)to=<([^>]+)>.*status=(bounced|deferred)|\*\* (\S+@\S+|root|\S+) .*(unrouteable|unknown user|does not exist|rejected)`)
	runPartsOKRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

// cronInterval approximates the longest time between two runs of a
// schedule: how often it fires within a day, but never less than the
// longest gap its day restrictions allow (an hourly job on weekdays only
// does not run from Friday night to Monday).
func cronInterval(sched string) time.Duration {
	d := cronEvery(sched)
	if f := strings.Fields(sched); len(f) == 5 {
		d = max(d, cronDayGap(f[2], f[3], f[4]))
	}
	return d
}

// cronDayGap is the longest gap the day-of-month, month and day-of-week
// fields allow (0 when every day is allowed). When both day fields are
// restricted cron runs on either, so the shorter gap applies.
func cronDayGap(dom, month, dow string) time.Duration {
	const day = 24 * time.Hour
	switch {
	case month != "*":
		return 366 * day
	case dom != "*" && dow != "*":
		return min(31*day, dowGap(dow))
	case dom != "*":
		return 31 * day
	case dow != "*":
		return dowGap(dow)
	}
	return 0
}

var dowNames = map[string]int{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}

// dowGap is the longest gap between allowed days of the week, e.g. 3 days
// for "1-5" (Friday to Monday). Unparseable fields count as a week.
func dowGap(field string) time.Duration {
	const day = 24 * time.Hour
	num := func(s string) (int, bool) {
		if n, ok := dowNames[strings.ToLower(s)]; ok {
			return n, true
		}
		n, err := strconv.Atoi(s)
		return n % 7, err == nil && n >= 0 && n <= 7
	}
	var on [7]bool
	for _, item := range strings.Split(field, ",") {
		rng, stepS, hasStep := strings.Cut(item, "/")
		stepN := 1
		if hasStep {
			n, err := strconv.Atoi(stepS)
			if err != nil || n <= 0 {
				return 7 * day
			}
			stepN = n
		}
		lo, hi := 0, 6
		if rng != "*" {
			a, b, isRange := strings.Cut(rng, "-")
			var ok bool
			if lo, ok = num(a); !ok {
				return 7 * day
			}
			hi = lo
			if isRange {
				if hi, ok = num(b); !ok {
					return 7 * day
				}
				if b == "7" {
					hi = 7
				}
			}
		}
		for d := lo; d <= hi; d += stepN {
			on[d%7] = true
		}
	}
	gap, prev, first := 0, -1, -1
	for d := 0; d < 7; d++ {
		if !on[d] {
			continue
		}
		if prev >= 0 {
			gap = max(gap, d-prev)
		} else {
			first = d
		}
		prev = d
	}
	if prev < 0 {
		return 7 * day
	}
	gap = max(gap, first+7-prev) // wrap around the week
	return time.Duration(gap) * day
}

// cronEvery approximates how often a schedule fires within the days it runs.
func cronEvery(sched string) time.Duration {
	switch sched {
	case "@hourly":
		return time.Hour
	case "@daily", "@midnight":
		return 24 * time.Hour
	case "@weekly":
		return 7 * 24 * time.Hour
	case "@monthly":
		return 31 * 24 * time.Hour
	case "@yearly", "@annually":
		return 366 * 24 * time.Hour
	}
	f := strings.Fields(sched)
	if len(f) != 5 {
		return 0
	}
	step := func(s string, unit time.Duration) time.Duration {
		if s == "*" {
			return unit
		}
		if v, ok := strings.CutPrefix(s, "*/"); ok {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				return time.Duration(n) * unit
			}
		}
		if n := strings.Count(s, ","); n > 0 && !strings.ContainsAny(s, "-/") {
			return 0 // a list: treat like the enclosing unit below
		}
		return -1
	}
	if d := step(f[0], time.Minute); d > 0 {
		return d
	}
	if d := step(f[1], time.Hour); d > 0 {
		return d
	}
	if f[1] != "*" && strings.Contains(f[1], ",") {
		return 24 * time.Hour / time.Duration(strings.Count(f[1], ",")+1)
	}
	return 24 * time.Hour // once a day; day restrictions: cronDayGap
}

// parseCrontab reads one crontab. System crontabs (/etc/crontab,
// /etc/cron.d) have a user field; user crontabs do not.
func parseCrontab(b []byte, source, owner string, system bool) []cronJob {
	var out []cronJob
	mailto := ""
	vars := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' {
			continue
		}
		if m := cronEnvRe.FindStringSubmatch(l); m != nil && !strings.ContainsAny(m[1], " \t") {
			if m[1] == "MAILTO" {
				mailto = strings.Trim(m[2], `"'`)
			}
			vars[m[1]] = strings.Trim(m[2], `"'`)
			continue
		}
		f := strings.Fields(l)
		var sched string
		var rest []string
		if strings.HasPrefix(f[0], "@") {
			sched, rest = f[0], f[1:]
		} else if len(f) >= 6 {
			sched, rest = strings.Join(f[:5], " "), f[5:]
		} else {
			continue
		}
		user := owner
		if system {
			if len(rest) < 2 {
				continue
			}
			user, rest = rest[0], rest[1:]
		}
		if len(rest) == 0 {
			continue
		}
		cmd := strings.Join(rest, " ")
		j := cronJob{source: source, user: user, schedule: sched, command: cmd, interval: cronInterval(sched), mailto: mailto, tags: cronTags(cmd)}
		// Dated names (db-$(date +\%F).gz) are globs: they are files the job
		// writes, checked by checkArtifact, not one log to read. So is a
		// backup the job writes to stdout (mysqldump > /backup/db.sql).
		redirects, archives := cronTargets(cronExpand(cmd, vars))
		for i, t := range redirects {
			if i == 0 && !strings.Contains(t, "*") && !archiveRe.MatchString(t) {
				j.output = t
				continue
			}
			if strings.Contains(t, "*") || archiveRe.MatchString(t) {
				j.artifacts = append(j.artifacts, t)
			}
		}
		if len(redirects) == 0 {
			for _, m := range cronRedirectRe.FindAllStringSubmatch(cmd, -1) {
				if t := strings.Trim(m[1], `"'`); t == "/dev/null" {
					j.output = t
					break
				}
			}
		}
		j.artifacts = dedupe(append(j.artifacts, archives...))
		out = append(out, j)
	}
	return out
}

func readCrontabs(env *Env) []cronJob {
	var jobs []cronJob
	if b, err := env.Files.ReadFile("/etc/crontab"); err == nil {
		jobs = append(jobs, parseCrontab(b, "/etc/crontab", "", true)...)
	}
	for _, p := range logsIn(env, "/etc/cron.d", regexp.MustCompile(`^[^.].*[^~]$`)) {
		if b, err := env.Files.ReadFile(p); err == nil {
			jobs = append(jobs, parseCrontab(b, p, "", true)...)
		}
	}
	for _, d := range []string{"/var/spool/cron/crontabs", "/var/spool/cron"} {
		for _, p := range logsIn(env, d, regexp.MustCompile(`^[^.]`)) {
			if b, err := env.Files.ReadFile(p); err == nil {
				jobs = append(jobs, parseCrontab(b, p, path.Base(p), false)...)
			}
		}
	}
	return jobs
}

// firstCommand is the program a cron command runs, if it is an absolute path.
func firstCommand(cmd string) string {
	f := strings.Fields(cmd)
	for len(f) > 0 && strings.Contains(f[0], "=") && !strings.HasPrefix(f[0], "/") {
		f = f[1:] // VAR=value prefixes
	}
	if len(f) > 0 && strings.HasPrefix(f[0], "/") {
		return strings.TrimRight(f[0], ";")
	}
	return ""
}

var shellRe = regexp.MustCompile(`^(?:/usr)?/bin/(?:ba|da|z|k)?sh$`)

// jobScript is the script a cron command runs: its first command, or the
// script given to a shell (/bin/bash /usr/local/bin/backup.sh).
func jobScript(cmd string) string {
	c := firstCommand(cmd)
	if !shellRe.MatchString(c) {
		return c
	}
	f := strings.Fields(cmd)
	for i, a := range f {
		if a == c {
			for _, s := range f[i+1:] {
				if strings.HasPrefix(s, "-") {
					continue
				}
				if strings.HasPrefix(s, "/") {
					return strings.TrimRight(s, ";")
				}
				return ""
			}
		}
	}
	return ""
}

func collectCron(ctx context.Context, env *Env) *Fact {
	f := newFact("cron")
	comms := processComms(env)
	cronRunning := len(comms["cron"]) > 0 || len(comms["crond"]) > 0
	jobs := readCrontabs(env)
	now := env.Now()

	// Mail delivery failures per recipient (MAILTO bounces).
	var mailLogs []string
	for _, n := range []string{"/var/log/mail.log", "/var/log/maillog", "/var/log/exim4/mainlog", "/var/log/exim/main.log"} {
		mailLogs = append(mailLogs, n)
	}
	bounces := map[string][]string{}
	for _, lp := range mailLogs {
		b, err := env.Files.Tail(lp, 512<<10)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			if m := mailBounceRe.FindStringSubmatch(l); m != nil {
				to := m[1]
				if to == "" {
					to = m[3]
				}
				bounces[strings.ToLower(to)] = append(bounces[strings.ToLower(to)], lp+": "+strings.TrimSpace(l))
			}
		}
	}

	var unchecked []string // commands/outputs this user cannot stat
	for _, j := range jobs {
		fields := map[string]any{
			"kind": "job", "job": j.schedule + " " + truncate(j.command, 160), "user": j.user, "source": j.source,
			"schedule": j.schedule, "cron_running": cronRunning,
		}
		ev := []Evidence{{Source: j.source, Excerpt: strings.TrimSpace(j.schedule + " " + map[bool]string{true: j.user + " ", false: ""}[strings.HasPrefix(j.source, "/etc/")] + j.command)}}
		problem := false

		if c := firstCommand(j.command); c != "" {
			if info, err := env.Files.StatMeta(c); err != nil && !errors.Is(err, fs.ErrNotExist) {
				// Permission denied (not root, a 0700 /root) or outside what
				// onduty may stat: unknown, not missing.
				fields["command_unchecked"], fields["command"] = true, c
				unchecked = append(unchecked, c)
			} else if err != nil {
				fields["command_missing"], fields["command"] = true, c
				ev = append(ev, Evidence{Source: "stat " + c, Excerpt: c + ": no such file (the job fails every time it runs)"})
				problem = true
			} else if info.Mode().IsRegular() && info.Mode()&0o111 == 0 {
				fields["not_executable"], fields["command"] = true, c
				ev = append(ev, Evidence{Source: "stat " + c, Excerpt: fmt.Sprintf("%s: mode %s, not executable (cron gets \"Permission denied\")", c, info.Mode())})
				problem = true
			}
		}

		if out := j.output; out != "" && out != "/dev/null" && strings.HasPrefix(out, "/") {
			fields["output"] = out
			if info, err := env.Files.StatMeta(out); err == nil {
				age := now.Sub(info.ModTime())
				fields["output_age"] = humanDuration(age.Seconds())
				if cronRunning && j.interval >= time.Hour && age > 2*j.interval+time.Hour {
					fields["stale"] = true
					ev = append(ev, Evidence{Source: "stat " + out, Excerpt: fmt.Sprintf("last modified %s (%s ago); the job should run every %s",
						info.ModTime().Format(time.RFC3339), humanDuration(age.Seconds()), humanDuration(j.interval.Seconds()))})
					problem = true
				}
				if b, err := env.Files.Tail(out, 64<<10); err == nil {
					// The last run's output: the final lines of the log.
					tail := lastLines(string(b), 30)
					var errs []string
					for _, l := range tail {
						if cronJobErrRe.MatchString(l) {
							errs = append(errs, strings.TrimSpace(l))
						}
					}
					if len(errs) > 0 && (j.interval == 0 || age < 2*j.interval+time.Hour || !cronRunning) {
						fields["log_errors"], fields["last_error"] = len(errs), errs[len(errs)-1]
						ev = append(ev, Evidence{Source: out, Excerpt: strings.Join(errs[max(0, len(errs)-5):], "\n")})
						problem = true
					}
				}
			} else if !errors.Is(err, fs.ErrNotExist) {
				fields["output_unchecked"] = true
				unchecked = append(unchecked, out)
			} else if cronRunning && j.interval >= time.Hour {
				// Never written although the crontab is older than two runs.
				if ci, err := env.Files.StatMeta(j.source); err == nil && now.Sub(ci.ModTime()) > 2*j.interval+time.Hour {
					fields["stale"], fields["output_age"] = true, "never written"
					ev = append(ev, Evidence{Source: "stat " + out, Excerpt: out + ": does not exist, although " + j.source + " was last changed " + humanDuration(now.Sub(ci.ModTime()).Seconds()) + " ago"})
					problem = true
				}
			}
		}
		// The files it writes and what it logs to syslog, from the crontab
		// line and the script it runs.
		arts, tags := j.artifacts, j.tags
		if sc := jobScript(j.command); sc != "" {
			if b, err := env.Files.ReadScript(sc); err == nil {
				a, t := scriptTargets(b)
				arts, tags = dedupe(append(append([]string{}, arts...), a...)), dedupe(append(append([]string{}, tags...), t...))
			}
		}
		for _, a := range arts {
			c, bad := checkArtifact(env, a, j, now, cronRunning)
			if !bad {
				continue
			}
			fields["artifact"], fields["artifact_newest"] = c.pattern, c.newest
			fields["artifact_size"] = humanBytes(uint64(c.size))
			fields["artifact_age"] = humanDuration(c.age.Seconds())
			fields["artifact_small"], fields["artifact_shrank"], fields["artifact_stale"] = c.small, c.shrank, c.stale
			if c.prevMedian > 0 {
				fields["artifact_prev_size"] = humanBytes(uint64(c.prevMedian))
			}
			why := []string{}
			if c.small {
				why = append(why, fmt.Sprintf("the newest is %d bytes", c.size))
			}
			if c.shrank && !c.small {
				why = append(why, "the newest is under a tenth of the ones before it ("+humanBytes(uint64(c.prevMedian))+")")
			}
			if c.stale {
				why = append(why, fmt.Sprintf("the newest was written %s ago; the job should run every %s", humanDuration(c.age.Seconds()), humanDuration(j.interval.Seconds())))
			}
			ev = append(ev, Evidence{Source: "ls -lt " + a + " (newest first)", Excerpt: strings.Join(c.listing, "\n") + "\n(" + strings.Join(why, "; ") + ")"})
			problem = true
			break
		}
		for _, tag := range tags {
			lines, src := tagLines(ctx, env, tag)
			run, at, timed := lastRun(lines, now)
			if len(run) == 0 || (timed && !recentEnough(at, now, j.interval)) {
				continue
			}
			var errs []string
			for _, l := range run {
				if cronJobErrRe.MatchString(l) {
					errs = append(errs, l)
				}
			}
			if len(errs) == 0 {
				continue
			}
			fields["log_tag"], fields["syslog_errors"], fields["syslog_last_error"] = tag, len(errs), errs[len(errs)-1]
			ev = append(ev, Evidence{Source: src + " (lines tagged " + tag + ", latest run)", Excerpt: strings.Join(errs[max(0, len(errs)-5):], "\n")})
			problem = true
			break
		}
		if j.mailto != "" {
			n := 0
			var lines []string
			for _, to := range strings.Split(j.mailto, ",") {
				to = strings.ToLower(strings.TrimSpace(to))
				n += len(bounces[to])
				lines = append(lines, bounces[to]...)
			}
			if n > 0 {
				fields["mailto"], fields["mail_bounces"] = j.mailto, n
				ev = append(ev, Evidence{Source: "mail log", Excerpt: strings.Join(lines[max(0, len(lines)-5):], "\n")})
				problem = true
			}
		}
		if problem {
			f.add(fields, ev...)
		}
	}

	// Unread cron mail piling up in local mailboxes.
	cronMailboxes(env, jobs, now, f)

	// run-parts directories: scripts it silently skips.
	debian := env.Files.Exists("/etc/debian_version")
	for _, d := range []string{"/etc/cron.hourly", "/etc/cron.daily", "/etc/cron.weekly", "/etc/cron.monthly"} {
		ents, err := env.Files.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range ents {
			name := e.Name()
			if strings.HasPrefix(name, ".") || !e.Type().IsRegular() {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			why := ""
			switch {
			case info.Mode()&0o111 == 0:
				why = "not executable: run-parts skips it without a word"
			case debian && !runPartsOKRe.MatchString(name):
				why = "its name has characters other than letters, digits, _ and -: Debian's run-parts skips it without a word"
			}
			if why == "" {
				continue
			}
			p := d + "/" + name
			f.add(map[string]any{
				"kind": "run-parts", "job": p, "user": "root", "source": d, "skipped_script": true, "skip_reason": why, "cron_running": cronRunning,
			}, Evidence{Source: "stat " + p, Excerpt: fmt.Sprintf("%s  %s: %s", info.Mode(), p, why)})
		}
	}

	// cron's own complaints: output thrown away, mail failures, bad crontabs.
	logs := logsIn(env, "/var/log", regexp.MustCompile(`^(syslog|messages|cron|cron\.log)$`))
	scan := scanLogs(env, logs, cronDaemonRe, 512<<10)
	if systemdRunning(env) {
		for _, u := range []string{"cron.service", "crond.service"} {
			jr, err := env.Runner.Run(ctx, "journalctl", "-u", u, "-b", "--no-pager", "-o", "short-iso", "-n", "500")
			if err != nil || jr.ExitCode != 0 || journalLimited(env, jr) {
				continue
			}
			var hits []string
			for _, l := range strings.Split(jr.Stdout, "\n") {
				if cronDaemonRe.MatchString(l) {
					hits = append(hits, strings.TrimSpace(l))
				}
			}
			if len(hits) > 0 {
				scan.count += len(hits)
				scan.last = hits[len(hits)-1]
				scan.evidence = append(scan.evidence, Evidence{Source: jr.Cmd, Excerpt: strings.Join(hits[max(0, len(hits)-5):], "\n")})
			}
		}
	}
	if scan.count > 0 {
		f.add(map[string]any{
			"kind": "daemon", "job": "cron", "cron_errors": scan.count, "last_error": scan.last, "cron_running": cronRunning,
		}, scan.evidence...)
	}
	if len(unchecked) > 0 {
		env.vis().limit(fmt.Sprintf("cron: %d job command(s) or output file(s) could not be checked as this user, e.g. %s", len(unchecked), unchecked[0]))
	}
	sort.SliceStable(f.Records, func(i, j int) bool { return cronScore(f.Records[i].Fields) > cronScore(f.Records[j].Fields) })
	return f
}

// cronScore orders records: concrete job failures first.
func cronScore(r map[string]any) int {
	s := 0
	for k, w := range map[string]int{"log_errors": 8, "command_missing": 8, "not_executable": 8, "artifact_small": 8, "artifact_shrank": 8, "syslog_errors": 8, "stale": 6, "artifact_stale": 6, "mail_unread": 4, "mail_bounces": 4, "skipped_script": 3, "cron_errors": 2} {
		if v, ok := r[k]; ok && v != false && v != 0 {
			s += w
		}
	}
	return s
}
