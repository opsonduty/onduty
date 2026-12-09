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

// systemdUnavailable recognises "no systemd here" outcomes.
func systemdUnavailable(res Result, err error) (string, bool) {
	switch {
	case errors.Is(err, ErrNotFound):
		return "systemctl not installed (no systemd)", true
	case err != nil:
		return err.Error(), true
	case strings.Contains(res.Stderr, "not been booted with systemd"),
		strings.Contains(res.Stderr, "Failed to connect to bus"):
		return "systemd is not running", true
	}
	return "", false
}

func collectSystemdFailed(ctx context.Context, env *Env) *Fact {
	f := newFact("systemd_failed")
	res, err := env.Runner.Run(ctx, "systemctl", "list-units", "--type=service", "--state=failed", "--no-legend", "--plain", "--no-pager")
	if why, ok := systemdUnavailable(res, err); ok {
		return f.unavailable("%s", why)
	}
	for i, u := range parseFailedUnits(res.Stdout) {
		ev := []Evidence{{Source: res.Cmd, Excerpt: strings.Join([]string{u.unit, u.load, u.active, u.sub, u.description}, " ")}}
		lastLog := ""
		if i < 5 { // bound the number of journal reads
			if jr, err := env.Runner.Run(ctx, "journalctl", "-u", u.unit, "-b", "--no-pager", "-o", "short-iso", "-n", "15"); err == nil && jr.ExitCode == 0 && !journalLimited(env, jr) {
				lines := lastLines(jr.Stdout, 15)
				if len(lines) > 0 {
					lastLog = lines[len(lines)-1]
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
