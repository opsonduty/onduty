package collect

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Time daemons by process name (comm is cut at 15 characters).
var timeDaemons = []struct{ comm, name string }{
	{"chronyd", "chronyd"}, {"systemd-timesyn", "systemd-timesyncd"}, {"ntpd", "ntpd"}, {"openntpd", "openntpd"},
}

var timeUnits = []string{"chrony.service", "chronyd.service", "systemd-timesyncd.service", "ntp.service", "ntpd.service", "ntpsec.service"}

var (
	// What time daemons log when the clock is off or cannot be disciplined.
	clockLogRe = regexp.MustCompile(`(?i)system clock wrong by|can't synchronise: no (selectable|majority)|no suitable source for synchronisation|time correction of -?[0-9.]+ seconds exceeds sanity limit|no servers (can be used|reachable)|timed out waiting for reply from .*:123|clock (is )?unsynchroni[sz]ed|ntp.*(not synchroni[sz]ed|unsynchroni[sz]ed)|clock skew detected|time drift detected`)
	// Symptoms elsewhere that only a wrong clock explains: a certificate
	// that is "not yet valid", a remote API rejecting our timestamps.
	clockSymptomRe = regexp.MustCompile(`(?i)certificate (is )?not yet valid|not yet valid.*certificate|current time \S+ is before|certificate.*notBefore|RequestTimeTooSkewed|request time too skewed|clock skew too great|signature (has )?expired.*(time|clock)|token used before issued|issued in the future|iat.*in the future`)
	// Offsets: chronyd "System clock wrong by -3600.004 seconds",
	// ntpd "time correction of 3600 seconds exceeds sanity limit".
	clockWrongByRe = regexp.MustCompile(`(?i)(?:system clock wrong by|time correction of) (-?[0-9]+(?:\.[0-9]+)?) seconds`)
	chronyTimeRe   = regexp.MustCompile(`(?m)^System time\s*:\s*([0-9.]+) seconds (fast|slow) of NTP time`)
	chronyLeapRe   = regexp.MustCompile(`(?m)^Leap status\s*:\s*(.+)$`)
)

// futureLead is how far ahead of now a file time must be to say the clock went back.
const futureLead = 5 * time.Minute

func collectTimeSync(ctx context.Context, env *Env) *Fact {
	f := newFact("time_sync")
	fields := map[string]any{"synced": "unknown"}
	var ev []Evidence
	comms := processComms(env)
	daemon := ""
	for _, d := range timeDaemons {
		if len(comms[d.comm]) > 0 {
			daemon = d.name
			break
		}
	}
	fields["daemon"] = daemon
	offset, haveOffset, offsetSrc := 0.0, false, ""

	// chronyc talks to the local chronyd only (unix socket or 127.0.0.1:323).
	if daemon == "chronyd" {
		if res, err := env.Runner.Run(ctx, "chronyc", "-n", "tracking"); err == nil && res.ExitCode == 0 {
			ev = append(ev, Evidence{Source: res.Cmd, Excerpt: strings.Join(lastLines(res.Stdout, 14), "\n")})
			if m := chronyTimeRe.FindStringSubmatch(res.Stdout); m != nil {
				v, _ := strconv.ParseFloat(m[1], 64)
				if m[2] == "slow" {
					v = -v
				}
				offset, haveOffset, offsetSrc = v, true, res.Cmd
			}
			if m := chronyLeapRe.FindStringSubmatch(res.Stdout); m != nil {
				if strings.Contains(strings.ToLower(m[1]), "not synchronised") {
					fields["synced"] = "no"
				} else {
					fields["synced"] = "yes"
				}
			}
		}
	}
	if systemdRunning(env) {
		if res, err := env.Runner.Run(ctx, "timedatectl", "show"); err == nil && res.ExitCode == 0 {
			kv := map[string]string{}
			for _, l := range strings.Split(res.Stdout, "\n") {
				if k, v, ok := strings.Cut(l, "="); ok {
					kv[k] = strings.TrimSpace(v)
				}
			}
			ev = append(ev, Evidence{Source: res.Cmd, Excerpt: fmt.Sprintf("NTP=%s\nNTPSynchronized=%s\nTimezone=%s", kv["NTP"], kv["NTPSynchronized"], kv["Timezone"])})
			fields["ntp_enabled"] = kv["NTP"] == "yes"
			if fields["synced"] == "unknown" && kv["NTPSynchronized"] != "" {
				fields["synced"] = kv["NTPSynchronized"]
			}
		}
	}
	// A daemon that runs but is not synchronised is what matters; with no
	// daemon at all "not synchronised" is expected (containers) and not reported.
	fields["unsynced"] = daemon != "" && fields["synced"] == "no"

	// Logs: the daemons' own complaints, and symptoms in applications.
	logs := appLogs(env)
	logs = dedupe(append(logs, logsIn(env, "/var/log/chrony", regexp.MustCompile(`\.log$`))...))
	clk := scanRecentLogs(env, logs, clockLogRe, 256<<10)
	if systemdRunning(env) {
		for _, u := range timeUnits {
			jr, err := env.Runner.Run(ctx, "journalctl", "-u", u, "-b", "--no-pager", "-o", "short-iso", "-n", "200")
			if err != nil || jr.ExitCode != 0 || journalLimited(env, jr) {
				continue
			}
			var hits []string
			since := env.Now().Add(-logRecent)
			for _, l := range strings.Split(jr.Stdout, "\n") {
				if clockLogRe.MatchString(l) && !tooOld(l, since) {
					hits = append(hits, strings.TrimSpace(l))
				}
			}
			if len(hits) > 0 {
				clk.count += len(hits)
				clk.last = hits[len(hits)-1]
				clk.evidence = append(clk.evidence, Evidence{Source: jr.Cmd, Excerpt: strings.Join(hits[max(0, len(hits)-5):], "\n")})
			}
		}
	}
	// The daemon's complaints are history once it says the clock is
	// synchronised now (e.g. the routine "System clock wrong by" step when a
	// VM boots): keep them as evidence, do not report them.
	if fields["synced"] == "yes" {
		fields["past_clock_log_hits"] = clk.count
		clk.count, clk.last = 0, ""
	}
	if !haveOffset && clk.count > 0 {
		for _, e := range clk.evidence {
			for _, l := range strings.Split(e.Excerpt, "\n") {
				if m := clockWrongByRe.FindStringSubmatch(l); m != nil {
					// Both are the correction still to apply: positive means the
					// clock is behind. offset is positive when the clock is ahead.
					v, _ := strconv.ParseFloat(m[1], 64)
					offset = -v
					haveOffset, offsetSrc = true, e.Source
				}
			}
		}
	}
	sym := scanRecentLogs(env, logs, clockSymptomRe, 256<<10)
	fields["clock_log_hits"], fields["last_clock_log"] = clk.count, clk.last
	fields["symptom_hits"], fields["last_symptom"] = sym.count, sym.last
	ev = append(ev, clk.evidence...)
	ev = append(ev, sym.evidence...)

	// Files modified "in the future": the clock was set back since they were written.
	now := env.Now()
	var lead time.Duration
	leadFile := ""
	check := func(p string) {
		if info, err := env.Files.StatMeta(p); err == nil {
			if d := info.ModTime().Sub(now); d > lead {
				lead, leadFile = d, p
			}
		}
	}
	for _, p := range logs {
		check(p)
	}
	if lead > futureLead {
		fields["future_file"], fields["future_lead"] = leadFile, humanDuration(lead.Seconds())
		fields["future_lead_s"] = int64(lead.Seconds())
		ev = append(ev, Evidence{Source: "stat " + leadFile, Excerpt: fmt.Sprintf("modified %s, %s after the current system time %s",
			mtimeOf(env, leadFile).Format(time.RFC3339), humanDuration(lead.Seconds()), now.Format(time.RFC3339))})
		if !haveOffset {
			offset, haveOffset, offsetSrc = -lead.Seconds(), true, "file times ahead of the clock (a lower bound)"
		}
	}
	if haveOffset {
		fields["offset_s"] = round1(offset)
		fields["offset_abs_s"] = round1(math.Abs(offset))
		fields["offset_source"] = offsetSrc
		if math.Abs(offset) >= 0.5 { // below that, nothing worth saying
			dir := "ahead of"
			if offset < 0 {
				dir = "behind"
			}
			fields["offset_text"] = fmt.Sprintf("%s %s real time", humanOffset(round1(math.Abs(offset))), dir)
		}
	}
	f.add(fields, ev...)
	return f
}

func mtimeOf(env *Env, p string) time.Time {
	if info, err := env.Files.StatMeta(p); err == nil {
		return info.ModTime()
	}
	return time.Time{}
}

// humanOffset formats seconds with sub-second precision when small.
func humanOffset(s float64) string {
	if s < 60 {
		return strconv.FormatFloat(s, 'f', -1, 64) + "s"
	}
	return humanDuration(s)
}
