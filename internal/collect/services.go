package collect

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
)

// service describes a well-known daemon onduty knows how to check.
// systemdLineRe marks journal lines written by systemd itself (PID 1 or a
// user manager), not by the service.
var systemdLineRe = regexp.MustCompile(`\ssystemd\[\d+\]:`)

type service struct {
	name     string
	units    []string
	procs    []string
	binaries []string
	logs     []string
	errRe    *regexp.Regexp
	ports    []int // default listening ports, when an error names none
}

var services = []service{
	{
		name: "nginx", units: []string{"nginx.service"}, procs: []string{"nginx"},
		binaries: []string{"/usr/sbin/nginx"},
		logs:     []string{"/var/log/nginx/error.log"},
		errRe:    regexp.MustCompile(`\[(emerg|alert|crit)\]`),
		ports:    []int{80, 443},
	},
	{
		name: "apache", units: []string{"apache2.service", "httpd.service"}, procs: []string{"apache2", "httpd"},
		binaries: []string{"/usr/sbin/apache2", "/usr/sbin/httpd"},
		logs:     []string{"/var/log/apache2/error.log", "/var/log/httpd/error_log"},
		errRe:    regexp.MustCompile(`\[(\w+:)?(emerg|alert|crit)\]|AH00(015|072|526|558)`),
		ports:    []int{80, 443},
	},
	{
		name: "mysql", units: []string{"mysql.service", "mariadb.service", "mysqld.service"}, procs: []string{"mysqld", "mariadbd"},
		binaries: []string{"/usr/sbin/mysqld", "/usr/sbin/mariadbd", "/usr/libexec/mysqld", "/usr/libexec/mariadbd"},
		logs:     []string{"/var/log/mysql/error.log", "/var/log/mariadb/mariadb.log", "/var/log/mysqld.log"},
		errRe:    regexp.MustCompile(`\[ERROR\]`),
		ports:    []int{3306},
	},
}

// systemdRunning reports whether systemd is the init (PID 1). systemctl can
// answer is-enabled from unit files even when systemd is not running (e.g.
// in containers), but then the answer says nothing about intent.
func systemdRunning(env *Env) bool {
	b, err := env.Files.ReadFile("/proc/1/comm")
	return err == nil && strings.TrimSpace(string(b)) == "systemd"
}

// unitExpected asks systemd whether a unit is meant to run. Without systemd
// as init (containers, other inits) an installed service is assumed to be expected.
func unitExpected(ctx context.Context, env *Env, units []string) (expected bool, unit string, ev *Evidence) {
	if !systemdRunning(env) {
		return true, "", nil
	}
	for _, u := range units {
		res, err := env.Runner.Run(ctx, "systemctl", "is-enabled", u)
		if err != nil { // systemctl missing or failing: no systemd to ask
			return true, "", nil
		}
		state := strings.TrimSpace(res.Stdout)
		e := &Evidence{Source: res.Cmd, Excerpt: strings.TrimSpace(res.Stdout + "\n" + res.Stderr)}
		switch state {
		case "enabled", "enabled-runtime", "static", "alias", "indirect", "generated":
			return true, u, e
		case "disabled", "masked", "masked-runtime", "linked", "linked-runtime":
			return false, u, e
		}
		if _, noSystemd := systemdUnavailable(env, res, nil); noSystemd {
			return true, "", nil
		}
	}
	return true, "", nil
}

func collectServices(ctx context.Context, env *Env) *Fact {
	f := newFact("services")
	comms := processComms(env)
	for _, s := range services {
		installed := ""
		for _, b := range s.binaries {
			if env.Files.Exists(b) {
				installed = b
				break
			}
		}
		if installed == "" {
			continue
		}
		var pids []int
		for _, p := range s.procs {
			pids = append(pids, comms[p]...)
		}
		running := len(pids) > 0
		expected, unit, unitEv := unitExpected(ctx, env, s.units)

		var ev []Evidence
		procEv := Evidence{Source: "/proc/*/comm"}
		if running {
			procEv.Excerpt = fmt.Sprintf("%s running: pids %v", s.name, pids)
		} else {
			procEv.Excerpt = fmt.Sprintf("no process named %s is running (binary %s is installed)", strings.Join(s.procs, " or "), installed)
		}
		ev = append(ev, procEv)
		if unitEv != nil {
			ev = append(ev, *unitEv)
		}

		// Most recent serious errors: log files, then the unit journal.
		var errLines, generic, unreadable []string
		for _, lp := range s.logs {
			b, err := env.Files.Tail(lp, 128<<10)
			if errors.Is(err, fs.ErrPermission) {
				unreadable = append(unreadable, lp)
				ev = append(ev, Evidence{Source: lp, Excerpt: "permission denied: this log could not be read (run onduty as root to see it)"})
				continue
			}
			if err != nil {
				continue
			}
			var hits []string
			for _, l := range strings.Split(string(b), "\n") {
				if s.errRe.MatchString(l) {
					hits = append(hits, strings.TrimSpace(l))
				}
			}
			if len(hits) > 0 {
				hits = hits[max(0, len(hits)-5):]
				errLines = append(errLines, hits...)
				ev = append(ev, Evidence{Source: lp, Excerpt: strings.Join(hits, "\n")})
			}
		}
		if unit != "" && !running {
			if jr, err := env.Runner.Run(ctx, "journalctl", "-u", unit, "-b", "--no-pager", "-o", "short-iso", "-n", "20"); err == nil && jr.ExitCode == 0 && !journalLimited(env, jr) {
				if lines := lastLines(jr.Stdout, 20); len(lines) > 0 && !strings.Contains(lines[0], "No entries") {
					ev = append(ev, Evidence{Source: jr.Cmd, Excerpt: strings.Join(lines, "\n")})
					for _, l := range lines {
						switch {
						case s.errRe.MatchString(l) && !systemdLineRe.MatchString(l):
							errLines = append(errLines, l)
						case strings.Contains(l, "Failed"):
							generic = append(generic, l)
						}
					}
				}
			}
		}
		// The daemon's own error says why; systemd's "Failed to start ..."
		// and "Failed with result 'exit-code'" always come after it and
		// only say that it failed. They are the last error only when the
		// daemon logged none.
		lastErr := ""
		if len(errLines) > 0 {
			lastErr = errLines[len(errLines)-1]
		} else if len(generic) > 0 {
			lastErr = generic[len(generic)-1]
		}
		errLines = append(errLines, generic...)
		fields := map[string]any{
			"name": s.name, "installed": true, "binary": installed, "running": running,
			"pids": len(pids), "expected_running": expected, "unit": unit,
			"last_error": lastErr, "error_count": len(errLines),
			"unreadable_logs": strings.Join(unreadable, ", "),
		}
		// "Address already in use": name whoever holds the port.
		if !running {
			if port, ok := conflictPort(errLines, s.ports); ok {
				fields["port"] = port
				if holder, hev := portHolder(env, port); hev != nil {
					fields["port_holder"] = holder
					ev = append(ev, *hev)
				}
			}
		}
		f.add(fields, ev...)
	}
	return f
}

var (
	// Errno 98 is EADDRINUSE on Linux. nginx 1.18 built against glibc 2.32+
	// (Ubuntu 22.04) has no message for it and logs "(98: Unknown error)";
	// apache logs "(98)Address already in use".
	inUseRe = regexp.MustCompile(`(?i)address already in use|EADDRINUSE|\(98(?:\)|: )`)
	// An address:port, never a time of day ("10:00:00"): an IPv4 address, a
	// bracketed IPv6 address, a wildcard or a host name before the colon.
	addrPortRe = regexp.MustCompile(`(?:\b[0-9]{1,3}(?:\.[0-9]{1,3}){3}|\]|\*|\blocalhost):([0-9]{1,5})\b`)
	portWordRe = regexp.MustCompile(`(?i)\bport:?\s+([0-9]{1,5})\b`)
)

// conflictPort finds the port named by the most recent "Address already in
// use" error (nginx: bind() to 0.0.0.0:80 failed; apache: could not bind to
// address [::]:80; mysqld: ... running on port: 3306). It falls back to the
// service's first default port when the error names none.
func conflictPort(errLines []string, defaults []int) (int, bool) {
	at := -1
	for i, l := range errLines {
		if inUseRe.MatchString(l) {
			at = i
		}
	}
	if at < 0 {
		return 0, false
	}
	try := func(l string) (int, bool) {
		for _, re := range []*regexp.Regexp{addrPortRe, portWordRe} {
			if m := re.FindStringSubmatch(l); m != nil {
				if p, err := strconv.Atoi(m[1]); err == nil && p > 0 && p < 65536 {
					return p, true
				}
			}
		}
		return 0, false
	}
	if p, ok := try(errLines[at]); ok {
		return p, true
	}
	for _, l := range errLines[at:] { // mysqld names the port on a later line
		if p, ok := try(l); ok {
			return p, true
		}
	}
	if len(defaults) > 0 {
		return defaults[0], true
	}
	return 0, false
}
