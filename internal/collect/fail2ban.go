package collect

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strings"
	"time"
)

var (
	// fail2ban.log: "2026-12-10 10:00:00,123 fail2ban.actions [811]: NOTICE  [sshd] Ban 203.0.113.7"
	f2bActionRe = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}).*\[([^\]]+)\]\s+(Restore Ban|Ban|Unban)\s+(\S+)`)
	f2bFoundRe  = regexp.MustCompile(`\[([^\]]+)\]\s+Found\s+(\S+)`)
	// sshd: "Accepted publickey for deploy from 203.0.113.7 port 51234 ssh2"
	sshAcceptedRe = regexp.MustCompile(`Accepted (\S+) for (\S+) from (\S+) port \d+`)
	f2bJailListRe = regexp.MustCompile(`Jail list:\s*(.*)`)
	f2bBannedRe   = regexp.MustCompile(`Banned IP list:\s*(.*)`)
)

// utmp record layout on Linux (glibc, 64- and 32-bit alike): 384 bytes.
const (
	utmpSize        = 384
	utmpUserProcess = 7
)

type utmpEntry struct {
	user, line, host string
	t                time.Time
}

func parseUtmp(b []byte) []utmpEntry {
	var out []utmpEntry
	cstr := func(x []byte) string {
		if i := bytes.IndexByte(x, 0); i >= 0 {
			x = x[:i]
		}
		return string(x)
	}
	for off := 0; off+utmpSize <= len(b); off += utmpSize {
		r := b[off : off+utmpSize]
		if int16(binary.LittleEndian.Uint16(r[0:2])) != utmpUserProcess {
			continue
		}
		sec := int64(int32(binary.LittleEndian.Uint32(r[340:344])))
		out = append(out, utmpEntry{user: cstr(r[44:76]), line: cstr(r[8:40]), host: cstr(r[76:332]), t: time.Unix(sec, 0)})
	}
	return out
}

type sshLogin struct {
	user, method, line, source string
	n                          int
}

type f2bBan struct {
	jail, ip, at, line, source string
}

// fail2banBans returns current bans: from fail2ban-client when it answers
// (authoritative), else replayed from fail2ban.log (last action per jail+ip).
func fail2banBans(ctx context.Context, env *Env) (bans []f2bBan, found map[string]int) {
	found = map[string]int{}
	logBans := map[string]f2bBan{}
	var order []string
	for _, lp := range logsIn(env, "/var/log", regexp.MustCompile(`^fail2ban\.log$`)) {
		b, err := env.Files.Tail(lp, 2<<20)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			if m := f2bFoundRe.FindStringSubmatch(l); m != nil {
				found[m[2]]++
			}
			m := f2bActionRe.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			key := m[2] + "|" + m[4]
			if m[3] == "Unban" {
				delete(logBans, key)
				continue
			}
			if _, ok := logBans[key]; !ok {
				order = append(order, key)
			}
			logBans[key] = f2bBan{jail: m[2], ip: m[4], at: m[1], line: strings.TrimSpace(l), source: lp}
		}
	}

	res, err := env.Runner.Run(ctx, "fail2ban-client", "status")
	if err == nil && res.ExitCode == 0 {
		if m := f2bJailListRe.FindStringSubmatch(res.Stdout); m != nil {
			for _, j := range strings.Split(m[1], ",") {
				j = strings.TrimSpace(j)
				if j == "" {
					continue
				}
				jr, err := env.Runner.Run(ctx, "fail2ban-client", "status", j)
				if err != nil || jr.ExitCode != 0 {
					continue
				}
				bm := f2bBannedRe.FindStringSubmatch(jr.Stdout)
				if bm == nil {
					continue
				}
				for _, ip := range strings.Fields(bm[1]) {
					b := f2bBan{jail: j, ip: ip, source: jr.Cmd, line: "Banned IP list: " + truncate(bm[1], 300)}
					if lb, ok := logBans[j+"|"+ip]; ok {
						b.at, b.line = lb.at, lb.line+"\n"+jr.Cmd+": "+b.line
					}
					bans = append(bans, b)
				}
			}
			return bans, found
		}
	}
	for _, k := range order {
		if b, ok := logBans[k]; ok {
			bans = append(bans, b)
		}
	}
	return bans, found
}

// sshLogins returns successful SSH logins by source IP from the auth log
// (or the ssh unit's journal) and from wtmp (like `last`).
func sshLogins(ctx context.Context, env *Env) map[string]*sshLogin {
	out := map[string]*sshLogin{}
	add := func(ip, user, method, line, src string) {
		l := out[ip]
		if l == nil {
			l = &sshLogin{}
			out[ip] = l
		}
		l.n++
		l.user, l.method, l.line, l.source = user, method, line, src
	}
	files := logsIn(env, "/var/log", regexp.MustCompile(`^(auth\.log|secure|messages|syslog)$`))
	for _, lp := range files {
		b, err := env.Files.Tail(lp, 2<<20)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			if m := sshAcceptedRe.FindStringSubmatch(l); m != nil {
				add(m[3], m[2], m[1], strings.TrimSpace(l), lp)
			}
		}
	}
	if len(out) == 0 && systemdRunning(env) {
		for _, u := range []string{"ssh.service", "sshd.service"} {
			jr, err := env.Runner.Run(ctx, "journalctl", "-u", u, "-b", "--no-pager", "-o", "short-iso", "-n", "2000")
			if err != nil || jr.ExitCode != 0 || journalLimited(env, jr) {
				continue
			}
			for _, l := range strings.Split(jr.Stdout, "\n") {
				if m := sshAcceptedRe.FindStringSubmatch(l); m != nil {
					add(m[3], m[2], m[1], strings.TrimSpace(l), jr.Cmd)
				}
			}
		}
	}
	if b, err := env.Files.TailRaw("/var/log/wtmp", 2000*utmpSize); err == nil {
		cutoff := env.Now().Add(-90 * 24 * time.Hour)
		for _, e := range parseUtmp(b) {
			if net.ParseIP(e.host) == nil || e.t.Before(cutoff) {
				continue
			}
			if _, ok := out[e.host]; !ok {
				add(e.host, e.user, "wtmp", fmt.Sprintf("%s %s %s %s", e.user, e.line, e.host, e.t.UTC().Format(time.RFC3339)), "/var/log/wtmp  [like last -i]")
			}
		}
	}
	return out
}

// loggedIn returns who is logged in now, by remote IP (/run/utmp, like `who`).
func loggedIn(env *Env) map[string]utmpEntry {
	out := map[string]utmpEntry{}
	for _, p := range []string{"/run/utmp", "/var/run/utmp"} {
		b, err := env.Files.ReadFile(p)
		if err != nil {
			continue
		}
		for _, e := range parseUtmp(b) {
			if net.ParseIP(e.host) != nil {
				out[e.host] = e
			}
		}
		break
	}
	return out
}

// collectFail2ban reports bans that hit someone who logs in successfully:
// an administrator locked out (or, if the login was not theirs, a
// compromised account still using the box).
func collectFail2ban(ctx context.Context, env *Env) *Fact {
	f := newFact("fail2ban")
	bans, found := fail2banBans(ctx, env)
	if len(bans) == 0 {
		return f
	}
	logins := sshLogins(ctx, env)
	now := loggedIn(env)
	sort.SliceStable(bans, func(i, j int) bool { return bans[i].at > bans[j].at })
	total := len(bans)
	for _, b := range bans {
		l, ok := logins[b.ip]
		sess, in := now[b.ip]
		if !ok && !in {
			continue
		}
		fields := map[string]any{
			"ip": b.ip, "jail": b.jail, "banned_at": b.at, "failures": found[b.ip], "bans_total": total,
			"logged_in_now": in,
		}
		ev := []Evidence{{Source: b.source, Excerpt: b.line}}
		if ok {
			fields["user"], fields["method"], fields["logins"], fields["last_login"] = l.user, l.method, l.n, l.line
			ev = append(ev, Evidence{Source: l.source, Excerpt: l.line})
		}
		if in {
			if _, set := fields["user"]; !set {
				fields["user"] = sess.user
			}
			ev = append(ev, Evidence{Source: "/run/utmp  [like who]", Excerpt: fmt.Sprintf("%s %s %s since %s", sess.user, sess.line, sess.host, sess.t.UTC().Format(time.RFC3339))})
		}
		f.add(fields, ev...)
	}
	return f
}
