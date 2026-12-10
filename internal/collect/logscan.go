package collect

import (
	"errors"
	"io/fs"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// logsIn lists files directly in dir whose name matches re (no recursion).
func logsIn(env *Env, dir string, re *regexp.Regexp) []string {
	ents, err := env.Files.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.Type().IsRegular() && re.MatchString(e.Name()) {
			out = append(out, dir+"/"+e.Name())
		}
	}
	sort.Strings(out)
	return out
}

var topLevelLogRe = regexp.MustCompile(`(\.log|^syslog|^messages|^daemon\.log|^error_log)$`)

// appLogs are the logs where applications report what they could not do:
// /var/log/*.log, syslog/messages, and *.log / error_log one directory
// below /var/log (nginx, apache2, httpd, php-fpm, mysql, and each app's own
// directory such as /var/log/shop). Bounded: at most maxAppLogs files.
func appLogs(env *Env) []string {
	paths := logsIn(env, "/var/log", topLevelLogRe)
	ents, _ := env.Files.ReadDir("/var/log")
	subRe := regexp.MustCompile(`(\.log|error_log)$`)
	for _, e := range ents {
		if !e.IsDir() || skipLogDirs[e.Name()] {
			continue
		}
		paths = append(paths, logsIn(env, "/var/log/"+e.Name(), subRe)...)
	}
	kept := paths[:0]
	for _, p := range paths {
		if !accessLogRe.MatchString(p[strings.LastIndexByte(p, '/')+1:]) {
			kept = append(kept, p)
		}
	}
	paths = dedupe(kept)
	if len(paths) > maxAppLogs {
		paths = paths[:maxAppLogs]
	}
	return paths
}

const maxAppLogs = 200

// accessLogRe names request logs (access.log, access_log, ssl_access.log,
// other_vhosts_access.log, shop-access.log). Every line there holds text a
// remote client chose (URL, User-Agent, Referer), so they are never scanned
// for error signatures: a request with "User-Agent: Too many connections"
// must not raise a MySQL finding.
var accessLogRe = regexp.MustCompile(`(?i)access`)

// requestLineRe marks web server error-log lines about one request: nginx
// "..., client: 1.2.3.4, server: ..., request: ..." and apache
// "[client 1.2.3.4:5678]". They quote the decoded URL path, which a remote
// client controls ("open() \"/var/www/Too many connections\" failed"), so
// error signatures are not matched in them unless a caller asks (webroot,
// whose evidence is exactly these lines).
var requestLineRe = regexp.MustCompile(`, client: \S|\[client [^\]]+\]`)

// skipLogDirs hold binary or bookkeeping logs, never application errors.
var skipLogDirs = map[string]bool{"journal": true, "installer": true, "private": true}

func dedupe(s []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range s {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// logScan is what scanLogs found.
type logScan struct {
	count      int    // matching lines in all files
	last       string // most recent matching line (of the last file with a match)
	evidence   []Evidence
	unreadable []string
}

// logRecent is how far back a log line may be to say something is wrong
// now. Older lines describe a problem that may long be fixed.
const logRecent = 24 * time.Hour

type scanOpts struct {
	requests bool      // include request-scoped lines (see requestLineRe)
	since    time.Time // skip lines with a timestamp before this (zero: no window)
}

// scanLogs tails each file (up to maxBytes) and collects lines matching re,
// keeping up to 5 lines per file as evidence. Lines about one client request
// are skipped: see requestLineRe.
func scanLogs(env *Env, paths []string, re *regexp.Regexp, maxBytes int64) logScan {
	return scanLogsWith(env, paths, re, maxBytes, scanOpts{})
}

// scanRecentLogs is scanLogs limited to lines from the last logRecent.
// Lines without a recognisable timestamp are kept.
func scanRecentLogs(env *Env, paths []string, re *regexp.Regexp, maxBytes int64) logScan {
	return scanLogsWith(env, paths, re, maxBytes, scanOpts{since: env.Now().Add(-logRecent)})
}

// scanRequestLogs is scanRecentLogs including request-scoped lines.
func scanRequestLogs(env *Env, paths []string, re *regexp.Regexp, maxBytes int64) logScan {
	return scanLogsWith(env, paths, re, maxBytes, scanOpts{requests: true, since: env.Now().Add(-logRecent)})
}

// tooOld reports whether line carries a timestamp before since.
func tooOld(line string, since time.Time) bool {
	if since.IsZero() {
		return false
	}
	t, ok := logTime(line, since.Add(logRecent))
	return ok && t.Before(since)
}

var (
	logISORe    = regexp.MustCompile(`^\[?(\d{4}-\d{2}-\d{2})[T ](\d{2}:\d{2}:\d{2})(?:[.,]\d+)?(Z|[+-]\d{2}:?\d{2})?`)
	logSlashRe  = regexp.MustCompile(`^(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2})`)                                         // nginx
	logSyslogRe = regexp.MustCompile(`^([A-Z][a-z]{2} [ \d]\d \d{2}:\d{2}:\d{2})`)                                     // syslog, no year
	logApacheRe = regexp.MustCompile(`^\[[A-Z][a-z]{2} ([A-Z][a-z]{2} [ \d]\d \d{2}:\d{2}:\d{2})(?:\.\d+)? (\d{4})\]`) // apache
	logFPMRe    = regexp.MustCompile(`^\[(\d{2}-[A-Z][a-z]{2}-\d{4} \d{2}:\d{2}:\d{2})`)                               // php-fpm
)

// logTime reads the timestamp at the start of a log line in the common
// formats (ISO 8601 incl. journalctl short-iso, nginx, syslog, apache,
// php-fpm). Times without a zone are local. A syslog time has no year: it
// is taken as the latest one not after now.
func logTime(line string, now time.Time) (time.Time, bool) {
	line = strings.TrimSpace(line)
	if m := logISORe.FindStringSubmatch(line); m != nil {
		if m[3] != "" {
			z := strings.Replace(m[3], ":", "", 1)
			if z == "Z" {
				z = "+0000"
			}
			t, err := time.Parse("2006-01-02 15:04:05 -0700", m[1]+" "+m[2]+" "+z)
			return t, err == nil
		}
		t, err := time.ParseInLocation("2006-01-02 15:04:05", m[1]+" "+m[2], time.Local)
		return t, err == nil
	}
	if m := logSlashRe.FindStringSubmatch(line); m != nil {
		t, err := time.ParseInLocation("2006/01/02 15:04:05", m[1], time.Local)
		return t, err == nil
	}
	if m := logApacheRe.FindStringSubmatch(line); m != nil {
		t, err := time.ParseInLocation("Jan _2 15:04:05 2006", m[1]+" "+m[2], time.Local)
		return t, err == nil
	}
	if m := logFPMRe.FindStringSubmatch(line); m != nil {
		t, err := time.ParseInLocation("02-Jan-2006 15:04:05", m[1], time.Local)
		return t, err == nil
	}
	if m := logSyslogRe.FindStringSubmatch(line); m != nil {
		t, err := time.ParseInLocation("Jan _2 15:04:05 2006", m[1]+" "+strconv.Itoa(now.Year()), time.Local)
		if err != nil {
			return time.Time{}, false
		}
		if t.After(now.Add(24 * time.Hour)) {
			t = t.AddDate(-1, 0, 0)
		}
		return t, true
	}
	return time.Time{}, false
}

func scanLogsWith(env *Env, paths []string, re *regexp.Regexp, maxBytes int64, o scanOpts) logScan {
	var s logScan
	for _, p := range paths {
		b, err := env.Files.Tail(p, maxBytes)
		if errors.Is(err, fs.ErrPermission) {
			s.unreadable = append(s.unreadable, p)
			continue
		}
		if err != nil {
			continue
		}
		var hits []string
		for _, l := range strings.Split(string(b), "\n") {
			if re.MatchString(l) && (o.requests || !requestLineRe.MatchString(l)) && !tooOld(l, o.since) {
				hits = append(hits, strings.TrimSpace(l))
			}
		}
		if len(hits) == 0 {
			continue
		}
		s.count += len(hits)
		s.last = hits[len(hits)-1]
		ex := hits[max(0, len(hits)-5):]
		head := ""
		if len(hits) > 5 {
			head = "(" + itoa(len(hits)) + " matching lines, last 5)\n"
		}
		s.evidence = append(s.evidence, Evidence{Source: p, Excerpt: head + strings.Join(ex, "\n")})
	}
	return s
}
