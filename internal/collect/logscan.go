package collect

import (
	"errors"
	"io/fs"
	"regexp"
	"sort"
	"strings"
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
	paths = dedupe(paths)
	if len(paths) > maxAppLogs {
		paths = paths[:maxAppLogs]
	}
	return paths
}

const maxAppLogs = 200

// skipLogDirs hold binary or bookkeeping logs, never application errors.
var skipLogDirs = map[string]bool{"journal": true, "installer": true, "apt": true, "dist-upgrade": true, "unattended-upgrades": true, "private": true}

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

// scanLogs tails each file (up to maxBytes) and collects lines matching re,
// keeping up to 5 lines per file as evidence.
func scanLogs(env *Env, paths []string, re *regexp.Regexp, maxBytes int64) logScan {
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
			if re.MatchString(l) {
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
