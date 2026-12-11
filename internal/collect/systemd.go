package collect

import (
	"context"
	"errors"
	"strings"
)

type unitRow struct{ unit, load, active, sub, description string }

func parseFailedUnits(out string) []unitRow {
	var rows []unitRow
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(strings.TrimPrefix(strings.TrimSpace(l), "● "))
		if len(f) < 4 {
			continue
		}
		rows = append(rows, unitRow{f[0], f[1], f[2], f[3], strings.Join(f[4:], " ")})
	}
	return rows
}

// systemdUnavailable recognises "no systemd here" outcomes. When systemd
// is PID 1 but systemctl cannot reach it (a non-root user talks to it over
// the D-Bus system bus, and there is none), systemd is running: the report
// says what could not be checked instead.
func systemdUnavailable(env *Env, res Result, err error) (string, bool) {
	switch {
	case errors.Is(err, ErrNotFound):
		return "systemctl not installed (no systemd)", true
	case err != nil:
		return err.Error(), true
	case strings.Contains(res.Stderr, "Failed to connect to bus") && systemdRunning(env):
		return "systemd is running, but systemctl could not reach it as this user (no D-Bus system bus)", true
	case strings.Contains(res.Stderr, "not been booted with systemd"),
		strings.Contains(res.Stderr, "Failed to connect to bus"):
		return "systemd is not running", true
	}
	return "", false
}

// unitLastLog is the line that says why a unit failed: the unit's own last
// line (its process's error) rather than systemd's "Failed to start ...",
// which follows every failure and says nothing about the cause.
func unitLastLog(lines []string) string {
	for i := len(lines) - 1; i >= 0; i-- {
		if !strings.Contains(lines[i], " systemd[1]: ") && !strings.HasPrefix(lines[i], "-- ") {
			return lines[i]
		}
	}
	if len(lines) > 0 {
		return lines[len(lines)-1]
	}
	return ""
}

func collectSystemdFailed(ctx context.Context, env *Env) *Fact {
	f := newFact("systemd_failed")
	res, err := env.Runner.Run(ctx, "systemctl", "list-units", "--type=service", "--state=failed", "--no-legend", "--plain", "--no-pager")
	if why, ok := systemdUnavailable(env, res, err); ok {
		if strings.HasPrefix(why, "systemd is running") {
			env.vis().limit("systemd: systemctl could not reach systemd as this user (no D-Bus system bus; root talks to systemd directly); failed units were not checked")
		}
		return f.unavailable("%s", why)
	}
	for i, u := range parseFailedUnits(res.Stdout) {
		ev := []Evidence{{Source: res.Cmd, Excerpt: strings.Join([]string{u.unit, u.load, u.active, u.sub, u.description}, " ")}}
		lastLog := ""
		if i < 5 { // bound the number of journal reads
			if jr, err := env.Runner.Run(ctx, "journalctl", "-u", u.unit, "-b", "--no-pager", "-o", "short-iso", "-n", "15"); err == nil && jr.ExitCode == 0 && !journalLimited(env, jr) {
				lines := lastLines(jr.Stdout, 15)
				if len(lines) > 0 {
					lastLog = unitLastLog(lines)
					ev = append(ev, Evidence{Source: jr.Cmd, Excerpt: strings.Join(lines, "\n")})
				}
			}
		}
		f.add(map[string]any{
			"unit": u.unit, "load": u.load, "active": u.active, "sub": u.sub,
			"description": u.description, "last_log": lastLog,
		}, ev...)
	}
	return f
}
