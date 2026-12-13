package collect

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"time"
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
	// Without systemd: where it leaves traces of having been meant to run.
	logDirs  []string // any recently written log here
	pidFiles []string // a pid file written since init started
	pidDirs  []string // any *.pid here (mysqld names it after the host)
	scripts  []string // its name in SysV rc.d, OpenRC runlevels, runit
}

var services = []service{
	{
		name: "nginx", units: []string{"nginx.service"}, procs: []string{"nginx"},
		binaries: []string{"/usr/sbin/nginx"},
		logs:     []string{"/var/log/nginx/error.log"},
		errRe:    regexp.MustCompile(`\[(emerg|alert|crit)\]`),
		ports:    []int{80, 443},
		logDirs:  []string{"/var/log/nginx"},
		pidFiles: []string{"/run/nginx.pid", "/var/run/nginx.pid"},
		scripts:  []string{"nginx"},
	},
	{
		name: "apache", units: []string{"apache2.service", "httpd.service"}, procs: []string{"apache2", "httpd"},
		binaries: []string{"/usr/sbin/apache2", "/usr/sbin/httpd"},
		logs:     []string{"/var/log/apache2/error.log", "/var/log/httpd/error_log"},
		errRe:    regexp.MustCompile(`\[(\w+:)?(emerg|alert|crit)\]|AH00(015|072|526|558)`),
		ports:    []int{80, 443},
		logDirs:  []string{"/var/log/apache2", "/var/log/httpd"},
		pidFiles: []string{"/run/apache2/apache2.pid", "/var/run/apache2/apache2.pid", "/run/httpd/httpd.pid", "/var/run/httpd/httpd.pid"},
		scripts:  []string{"apache2", "httpd"},
	},
	{
		name: "mysql", units: []string{"mysql.service", "mariadb.service", "mysqld.service"}, procs: []string{"mysqld", "mariadbd"},
		binaries: []string{"/usr/sbin/mysqld", "/usr/sbin/mariadbd", "/usr/libexec/mysqld", "/usr/libexec/mariadbd"},
		logs:     []string{"/var/log/mysql/error.log", "/var/log/mariadb/mariadb.log", "/var/log/mysqld.log"},
		errRe:    regexp.MustCompile(`\[ERROR\]`),
		ports:    []int{3306},
		logDirs:  []string{"/var/log/mysql", "/var/log/mariadb"},
		pidFiles: []string{"/run/mysqld/mysqld.pid", "/var/run/mysqld/mysqld.pid", "/run/mariadb/mariadb.pid", "/var/run/mariadb/mariadb.pid"},
		pidDirs:  []string{"/var/lib/mysql"},
		scripts:  []string{"mysql", "mariadb", "mysqld"},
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
// as init (containers, other inits) the caller decides from other traces:
// noSystemd is true and expected is meaningless.
func unitExpected(ctx context.Context, env *Env, units []string) (expected bool, unit string, ev *Evidence, noSystemd bool) {
	if !systemdRunning(env) {
		return false, "", nil, true
	}
	for _, u := range units {
		res, err := env.Runner.Run(ctx, "systemctl", "is-enabled", u)
		if err != nil { // systemctl missing or failing: no systemd to ask
			return false, "", nil, true
		}
		state := strings.TrimSpace(res.Stdout)
		e := &Evidence{Source: res.Cmd, Excerpt: strings.TrimSpace(res.Stdout + "\n" + res.Stderr)}
		switch state {
		case "enabled", "enabled-runtime", "static", "alias", "indirect", "generated":
			return true, u, e, false
		case "disabled", "masked", "masked-runtime", "linked", "linked-runtime":
			return false, u, e, false
		}
		if _, noSystemd := systemdUnavailable(env, res, nil); noSystemd {
			return false, "", nil, true
		}
	}
	return true, "", nil, false
}

// intentWindow is how recent a trace must be to say a service stopped
// without systemd was meant to run.
const intentWindow = 24 * time.Hour

// meantToRun decides, without systemd, whether a stopped service is
// expected to run. An installed package alone is not enough: a web server
// replaced by another one, or a database moved to another host, stays
// installed for years. It is expected only on evidence that it was meant
// to run: enabled in another init system (SysV rc.d, OpenRC, runit), a pid
// file written since init started (it ran, then died without cleaning
// up), a log written in the last 24h, or an error timestamped in the last
// 24h. The evidence names what was found, or everything that was checked.
func meantToRun(env *Env, s service, errLines []string) (bool, Evidence) {
	now := env.Now()
	since := now.Add(-intentWindow)
	ev := Evidence{Source: "init scripts, pid files, log activity (no systemd)"}
	if p, ok := initEnabled(env, s.scripts); ok {
		ev.Excerpt = "enabled at boot by another init system: " + p
		return true, ev
	}
	// A pid file older than init was left in the image or before a reboot.
	initStart := since
	if age, _ := procAge(env, 1); age >= 0 {
		if t := now.Add(-time.Duration(age * float64(time.Second))); t.After(initStart) {
			initStart = t.Add(-2 * time.Second)
		}
	}
	pids := append([]string{}, s.pidFiles...)
	for _, d := range s.pidDirs {
		ents, _ := env.Files.ListMeta(d, 1000)
		for _, e := range ents {
			if strings.HasSuffix(e.Name(), ".pid") {
				pids = append(pids, d+"/"+e.Name())
			}
		}
	}
	for _, p := range pids {
		if st, err := env.Files.StatMeta(p); err == nil && st.Mode().IsRegular() && st.ModTime().After(initStart) {
			ev.Excerpt = fmt.Sprintf("pid file %s written %s ago, since init started, but no %s process runs",
				p, humanDuration(now.Sub(st.ModTime()).Seconds()), s.name)
			return true, ev
		}
	}
	for _, l := range errLines {
		if t, ok := logTime(l, now); ok && t.After(since) {
			ev.Excerpt = "error logged in the last 24h: " + l
			return true, ev
		}
	}
	newest, newestAt := "", time.Time{}
	for _, d := range s.logDirs {
		ents, _ := env.Files.ListMeta(d, 1000)
		for _, e := range ents {
			if e.Mode().IsRegular() && e.Size() > 0 && e.ModTime().After(newestAt) {
				newest, newestAt = d+"/"+e.Name(), e.ModTime()
			}
		}
	}
	for _, lp := range s.logs {
		if st, err := env.Files.StatMeta(lp); err == nil && st.Mode().IsRegular() && st.Size() > 0 && st.ModTime().After(newestAt) {
			newest, newestAt = lp, st.ModTime()
		}
	}
	if newest != "" && newestAt.After(since) {
		ev.Excerpt = fmt.Sprintf("%s written %s ago", newest, humanDuration(now.Sub(newestAt).Seconds()))
		return true, ev
	}
	last := "no non-empty log found"
	if newest != "" {
		last = fmt.Sprintf("newest log %s written %s ago", newest, humanDuration(now.Sub(newestAt).Seconds()))
	}
	ev.Excerpt = fmt.Sprintf("not enabled in any init system (checked %s), no pid file written since init started, "+
		"no error or log activity in the last 24h (%s): treated as stopped on purpose", strings.Join(s.scripts, ", "), last)
	return false, ev
}

// initEnabled finds a boot-time start link for one of names: SysV
// /etc/rc[2-5].d/S##name (and /etc/rc.d/rcN.d), OpenRC
// /etc/runlevels/{default,boot}/name, runit /etc/service/name,
// /var/service/name, /etc/runit/runsvdir/default/name. Metadata only.
func initEnabled(env *Env, names []string) (string, bool) {
	for _, base := range []string{"/etc", "/etc/rc.d"} {
		for _, lvl := range []string{"2", "3", "4", "5"} {
			dir := base + "/rc" + lvl + ".d"
			ents, _ := env.Files.ListMeta(dir, 1000)
			for _, e := range ents {
				n := e.Name()
				if len(n) < 4 || n[0] != 'S' || n[1] < '0' || n[1] > '9' || n[2] < '0' || n[2] > '9' {
					continue
				}
				for _, want := range names {
					if n[3:] == want {
						return dir + "/" + n, true
					}
				}
			}
		}
	}
	for _, dir := range []string{"/etc/runlevels/default", "/etc/runlevels/boot", "/etc/service", "/var/service", "/etc/runit/runsvdir/default"} {
		for _, want := range names {
			if _, err := env.Files.StatMeta(dir + "/" + want); err == nil {
				return dir + "/" + want, true
			}
		}
	}
	return "", false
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
		expected, unit, unitEv, noSystemd := unitExpected(ctx, env, s.units)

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
		if noSystemd && !running {
			var why Evidence
			expected, why = meantToRun(env, s, errLines)
			ev = append(ev, why)
		} else if noSystemd {
			expected = true
		}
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
