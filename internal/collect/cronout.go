package collect

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/mail"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
)

// What a cron job leaves behind, checked the way a sysadmin would:
//
//   - the files it writes (a backup, an export): the newest one stopped
//     changing, or is a few bytes (mysqldump failed and gzip compressed
//     nothing), or shrank to a fraction of the ones before it;
//   - what it sends to syslog with logger -t <tag> (or systemd-cat -t):
//     errors in the lines of its latest run;
//   - the mail cron sends with its output (MAILTO, or the crontab's
//     owner): unread cron mail piling up in a local mailbox, the newest
//     with errors.
//
// The files are found in the crontab line and in the script it runs
// (read only to find paths: nothing of it is quoted). Dated names such as
// db-$(date +\%F).sql.gz become globs (db-*.sql.gz).

var (
	cronSubstRe = regexp.MustCompile("\\$\\([^()]*(?:\\([^()]*\\)[^()]*)*\\)|`[^`]*`")
	cronVarRe   = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)[^}]*\}|\$([A-Za-z_][A-Za-z0-9_]*)`)
	// Redirections of stdout (>, >>, 1>, &>) and their target.
	cronOutRe = regexp.MustCompile(`(?:^|[\s;&|(])(?:1|&)?>>?\|?\s*("[^"]*"|'[^']*'|[^\s;&|>()]+)`)
	// A literal shell assignment: NAME=value, value without $( or backticks
	// other than dates (which become globs).
	cronAssignRe = regexp.MustCompile(`^\s*(?:export\s+|readonly\s+|local\s+)?([A-Za-z_][A-Za-z0-9_]*)=("[^"]*"|'[^']*'|[^\s;&|]*)\s*(?:;|$|#)`)
	// logger -t TAG / --tag TAG / --tag=TAG; systemd-cat -t TAG / --identifier=TAG.
	cronTagRe = regexp.MustCompile(`\b(?:logger|systemd-cat)\b[^|;&]*?\s(?:-[a-zA-Z]*t|--tag|--identifier)(?:=|\s+)["']?([A-Za-z0-9][A-Za-z0-9._-]{0,63})`)
	// Backup and dump files: these have a size worth checking.
	archiveRe = regexp.MustCompile(`(?i)\.(tar|tgz|tbz2?|txz|tzst|zip|7z|rar|gz|bz2|xz|zst|lz4|sql|dump|dmp|bak|backup|bson|rdb|snap|img|qcow2)(\*)?$`)
)

// cronExpand turns a shell command into one with literal paths: \% (cron's
// escape) becomes %, $(...) and `...` become *, and $VAR / ${VAR} become the
// variable's literal value from vars, or *.
func cronExpand(cmd string, vars map[string]string) string {
	cmd = strings.ReplaceAll(cmd, `\%`, "%")
	cmd = cronSubstRe.ReplaceAllString(cmd, "*")
	cmd = cronVarRe.ReplaceAllStringFunc(cmd, func(m string) string {
		sm := cronVarRe.FindStringSubmatch(m)
		name := sm[1] + sm[2]
		if v, ok := vars[name]; ok {
			return v
		}
		return "*"
	})
	return cmd
}

// Commands that write a backup or dump file named in their arguments. An
// archive path given to anything else (rm, find -delete, ls, a checksum)
// is read or removed, not written: a cleanup job is not a backup.
var archiveWriters = map[string]bool{
	"tar": true, "bsdtar": true, "zip": true, "7z": true, "7za": true, "rar": true,
	"mysqldump": true, "mariadb-dump": true, "mysqlpump": true, "pg_dump": true, "pg_dumpall": true, "pg_basebackup": true,
	"mongodump": true, "redis-cli": true, "sqlite3": true, "xtrabackup": true, "mariabackup": true,
	"gzip": true, "bzip2": true, "xz": true, "zstd": true, "dd": true, "qemu-img": true,
	// copies: only the destination (the last argument) is written
	"cp": true, "rsync": true, "mv": true, "scp": true, "install": true,
}

// Words that run the next command: sudo -u x tar ..., nice -n 10 pg_dump ...
var cmdPrefixes = map[string]bool{"sudo": true, "nice": true, "ionice": true, "env": true, "timeout": true, "nohup": true, "chronic": true, "cronic": true, "flock": true, "time": true, "exec": true}

// Options of the prefixes that take a value (sudo -u x, nice -n 10).
var prefixOptArgs = map[string]map[string]bool{
	"sudo": {"-u": true, "-g": true}, "nice": {"-n": true}, "ionice": {"-c": true, "-n": true},
	"flock": {"-w": true, "-E": true}, "timeout": {"-s": true, "-k": true},
}

// segmentCommand returns the command a pipeline segment runs and its
// arguments, past prefixes such as sudo -u x, nice -n 10, flock -n /lock,
// timeout 3600.
func segmentCommand(words []string) (string, []string) {
	prefix, optArg, positional := "", false, false
	for i, raw := range words {
		w := strings.Trim(raw, `"'()`)
		switch {
		case w == "":
			continue
		case optArg:
			optArg = false
			continue
		case strings.HasPrefix(w, "-"):
			optArg = prefixOptArgs[prefix][w]
			continue
		case strings.Contains(w, "=") && !strings.HasPrefix(w, "/"):
			continue // VAR=value
		case positional:
			positional = false // flock's lock file, timeout's duration
			continue
		}
		b := path.Base(w)
		if cmdPrefixes[b] {
			prefix, positional = b, b == "flock" || b == "timeout"
			continue
		}
		return b, words[i+1:]
	}
	return "", nil
}

var segmentSplitRe = regexp.MustCompile(`\|\||&&|[;|&]`)

// cronTargets returns the absolute files an expanded command writes to:
// its stdout redirections, in order, and the backup or dump files that a
// writing command is given (tar czf /backup/x.tgz, pg_dump -f /x.dump,
// cp x /backup/y.tar.gz, dd of=/backup/disk.img).
func cronTargets(exp string) (redirects, archives []string) {
	for _, m := range cronOutRe.FindAllStringSubmatch(exp, -1) {
		t := strings.Trim(m[1], `"'`)
		if strings.HasPrefix(t, "/") && !strings.HasPrefix(t, "/dev/") {
			redirects = append(redirects, path.Clean(t))
		}
	}
	for _, seg := range segmentSplitRe.Split(exp, -1) {
		// Redirections are counted above; drop them from the arguments.
		seg = cronOutRe.ReplaceAllString(seg, " ")
		cmd, args := segmentCommand(strings.Fields(seg))
		if !archiveWriters[cmd] {
			continue
		}
		if cmd == "cp" || cmd == "rsync" || cmd == "mv" || cmd == "scp" || cmd == "install" {
			if len(args) == 0 {
				continue
			}
			args = args[len(args)-1:]
		}
		for _, tok := range args {
			if k, v, ok := strings.Cut(tok, "="); ok && (strings.HasPrefix(k, "-") || k == "of") {
				tok = v // --file=/backup/x.dump, --result-file=..., dd of=...
			}
			tok = strings.Trim(tok, `"';()`)
			if strings.HasPrefix(tok, "/") && archiveRe.MatchString(tok) && !strings.HasPrefix(tok, "/dev/") {
				archives = append(archives, path.Clean(tok))
			}
		}
	}
	return
}

// cronTags returns the syslog identifiers a command logs under.
func cronTags(cmd string) []string {
	var out []string
	for _, m := range cronTagRe.FindAllStringSubmatch(cmd, -1) {
		out = append(out, m[1])
	}
	return out
}

// scriptTargets reads the script a job runs for the files it writes and
// the syslog tags it uses. Literal assignments (DEST=/backup) are
// followed; anything else is a glob.
func scriptTargets(b []byte) (artifacts, tags []string) {
	vars := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(l)
		if t == "" || t[0] == '#' {
			continue
		}
		if m := cronAssignRe.FindStringSubmatch(t); m != nil {
			vars[m[1]] = cronExpand(strings.Trim(m[2], `"'`), vars)
			continue
		}
		exp := cronExpand(t, vars)
		r, a := cronTargets(exp)
		for _, p := range r {
			// A script's own log may be written only on error (|| echo >> err.log):
			// its age says nothing. Dated or backup-like outputs do.
			if strings.Contains(p, "*") || archiveRe.MatchString(p) {
				artifacts = append(artifacts, p)
			}
		}
		artifacts = append(artifacts, a...)
		tags = append(tags, cronTags(t)...)
	}
	return dedupe(artifacts), dedupe(tags)
}

// artifactCheck is what checkArtifact found wrong with a job's output files.
type artifactCheck struct {
	pattern, newest string
	size            int64
	prevMedian      int64
	age             time.Duration
	small, shrank   bool
	stale           bool
	listing         []string
}

// checkArtifact looks at the newest file matching pattern. A file written
// in the last 10 minutes may still be being written: its size is not judged.
func checkArtifact(env *Env, pattern string, j cronJob, now time.Time, cronRunning bool) (artifactCheck, bool) {
	c := artifactCheck{pattern: pattern}
	dir, base := path.Dir(pattern), path.Base(pattern)
	if strings.Contains(dir, "*") || base == "*" {
		return c, false
	}
	ents, err := env.Files.ListMeta(dir, 5000)
	if err != nil {
		return c, false
	}
	var files []fs.FileInfo
	for _, e := range ents {
		if ok, _ := path.Match(base, e.Name()); ok && e.Mode().IsRegular() {
			files = append(files, e)
		}
	}
	if len(files) == 0 {
		return c, false
	}
	sort.Slice(files, func(i, k int) bool { return files[i].ModTime().After(files[k].ModTime()) })
	n := files[0]
	c.newest, c.size, c.age = dir+"/"+n.Name(), n.Size(), now.Sub(n.ModTime())
	for _, f := range files[:min(len(files), 5)] {
		c.listing = append(c.listing, fmt.Sprintf("%s  %8s  %s", f.ModTime().Format("2006-01-02 15:04"), humanBytes(uint64(f.Size())), dir+"/"+f.Name()))
	}
	if cronRunning && j.interval >= time.Hour && c.age > 2*j.interval+time.Hour {
		c.stale = true
	}
	if archiveRe.MatchString(base) && c.age > 10*time.Minute {
		if c.size < 100 {
			c.small = true
		}
		if len(files) >= 3 {
			var prev []int64
			for _, f := range files[1:min(len(files), 8)] {
				prev = append(prev, f.Size())
			}
			sort.Slice(prev, func(i, k int) bool { return prev[i] < prev[k] })
			c.prevMedian = prev[len(prev)/2]
			if c.prevMedian >= 10<<10 && c.size*10 < c.prevMedian {
				c.shrank = true
			}
		}
	}
	return c, c.stale || c.small || c.shrank
}

// tagLines returns the syslog lines logged under tag: from the journal
// when systemd runs, else from the syslog files.
func tagLines(ctx context.Context, env *Env, tag string) (lines []string, source string) {
	if systemdRunning(env) {
		res, err := env.Runner.Run(ctx, "journalctl", "-t", tag, "--no-pager", "-o", "short-iso", "-n", "300")
		if err == nil && res.ExitCode == 0 && !journalLimited(env, res) && !strings.Contains(res.Stdout, "-- No entries --") {
			for _, l := range strings.Split(res.Stdout, "\n") {
				if strings.TrimSpace(l) != "" && !strings.HasPrefix(l, "-- ") {
					lines = append(lines, strings.TrimSpace(l))
				}
			}
			if len(lines) > 0 {
				return lines, res.Cmd
			}
		}
	}
	re := regexp.MustCompile(`(?:^|\s)` + regexp.QuoteMeta(tag) + `(?:\[\d+\])?:\s`)
	var best time.Time
	for _, p := range logsIn(env, "/var/log", regexp.MustCompile(`^(syslog|messages|user\.log|cron|cron\.log)$`)) {
		b, err := env.Files.Tail(p, 1<<20)
		if err != nil {
			continue
		}
		var hits []string
		for _, l := range strings.Split(string(b), "\n") {
			if re.MatchString(l) {
				hits = append(hits, strings.TrimSpace(l))
			}
		}
		if len(hits) == 0 {
			continue
		}
		t, _ := logTime(hits[len(hits)-1], env.Now())
		if lines == nil || t.After(best) {
			lines, source, best = hits, p, t
		}
	}
	return lines, source
}

// lastRun returns the lines of the latest run: those within 30 minutes of
// the last line (the last 20 lines when lines have no timestamps), and
// when that run was.
func lastRun(lines []string, now time.Time) (run []string, at time.Time, timed bool) {
	if len(lines) == 0 {
		return nil, time.Time{}, false
	}
	last, ok := logTime(lines[len(lines)-1], now)
	if !ok {
		return lines[max(0, len(lines)-20):], time.Time{}, false
	}
	for i := len(lines) - 1; i >= 0; i-- {
		t, ok := logTime(lines[i], now)
		if ok && last.Sub(t) > 30*time.Minute {
			break
		}
		run = append([]string{lines[i]}, run...)
	}
	return run, last, true
}

// recentEnough says a run at t is the job's current state: within two of
// its intervals (a week when the interval is unknown).
func recentEnough(t, now time.Time, interval time.Duration) bool {
	limit := 7 * 24 * time.Hour
	if interval > 0 {
		limit = 2*interval + time.Hour
	}
	return now.Sub(t) <= limit
}

// cronMail is what one job's cron mail in a mailbox amounts to.
type cronMail struct {
	cmd, subject  string
	total, unread int
	newest        time.Time
	newestDate    string
	errs          []string // error lines of the newest message
}

// parseCronMail reads an mbox (its newest part) and sums up the messages
// cron sent, by job. Other messages are skipped: only headers are looked
// at until a message is known to come from cron.
func parseCronMail(b []byte) []*cronMail {
	by := map[string]*cronMail{}
	var order []string
	var hdr map[string]string
	var body []string
	inHdr, isCron, lastKey := false, false, ""
	flush := func() {
		if hdr == nil || !isCron {
			return
		}
		subj := hdr["subject"]
		cmd := subj
		if _, after, ok := strings.Cut(subj, "> "); ok {
			cmd = strings.TrimSpace(after)
		}
		m := by[cmd]
		if m == nil {
			m = &cronMail{cmd: cmd, subject: subj}
			by[cmd] = m
			order = append(order, cmd)
		}
		m.total++
		if !strings.Contains(hdr["status"], "R") {
			m.unread++
		}
		t, err := mail.ParseDate(hdr["date"])
		if err == nil && !t.Before(m.newest) {
			m.newest, m.newestDate = t, hdr["date"]
			m.errs = nil
			for _, l := range body {
				if cronJobErrRe.MatchString(l) && len(m.errs) < 5 {
					m.errs = append(m.errs, strings.TrimSpace(l))
				}
			}
		}
	}
	prevBlank := true
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "From ") && prevBlank {
			flush()
			hdr, body, inHdr, isCron, lastKey = map[string]string{}, nil, true, false, ""
			prevBlank = false
			continue
		}
		prevBlank = strings.TrimSpace(l) == ""
		if hdr == nil {
			continue
		}
		if inHdr {
			if prevBlank {
				inHdr = false
				isCron = strings.HasPrefix(hdr["subject"], "Cron <") || strings.Contains(hdr["from"], "(Cron Daemon)")
				continue
			}
			if (l[0] == ' ' || l[0] == '\t') && lastKey != "" {
				hdr[lastKey] += " " + strings.TrimSpace(l)
				continue
			}
			if k, v, ok := strings.Cut(l, ":"); ok {
				lastKey = strings.ToLower(strings.TrimSpace(k))
				hdr[lastKey] = strings.TrimSpace(v)
			}
			continue
		}
		if isCron && len(body) < 200 {
			body = append(body, l)
		}
	}
	flush()
	out := make([]*cronMail, 0, len(order))
	for _, k := range order {
		out = append(out, by[k])
	}
	return out
}

// cronMailboxes finds unread cron mail piling up in local mailboxes: at
// least 3 unread messages from one job, the newest recent and with errors.
func cronMailboxes(env *Env, jobs []cronJob, now time.Time, f *Fact) {
	seen := map[string]bool{}
	for _, dir := range []string{"/var/mail", "/var/spool/mail"} {
		ents, err := env.Files.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			name := e.Name()
			info, err := e.Info()
			if seen[name] || strings.HasPrefix(name, ".") || err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
				continue
			}
			seen[name] = true
			p := dir + "/" + name
			b, err := env.Files.Tail(p, 1<<20)
			if errors.Is(err, fs.ErrPermission) {
				env.vis().limit("cron: mailbox " + p + " is not readable as this user; unread cron mail piling up there is not checked")
				continue
			}
			if err != nil {
				continue
			}
			for _, m := range parseCronMail(b) {
				interval := time.Duration(0)
				for _, j := range jobs {
					if strings.TrimSpace(j.command) == m.cmd {
						interval = j.interval
					}
				}
				if m.unread < 3 || len(m.errs) == 0 || m.newest.IsZero() || !recentEnough(m.newest, now, interval) {
					continue
				}
				f.add(map[string]any{
					"kind": "mailbox", "job": truncate(m.cmd, 160), "user": name, "source": p, "mailbox": p,
					"mail_total": m.total, "mail_unread": m.unread, "mailbox_size": humanBytes(uint64(info.Size())),
					"mail_age": humanDuration(now.Sub(m.newest).Seconds()), "last_error": m.errs[len(m.errs)-1],
				}, Evidence{
					Source: p + " (cron's messages only)",
					Excerpt: fmt.Sprintf("%d message(s) from cron for this job, %d unread; mailbox %s\nnewest: Date: %s\nSubject: %s\n%s",
						m.total, m.unread, humanBytes(uint64(info.Size())), m.newestDate, m.subject, strings.Join(m.errs, "\n")),
				})
			}
		}
	}
}
