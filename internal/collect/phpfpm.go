package collect

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	fpmConfRe     = regexp.MustCompile(`\.conf$`)
	fpmLogRe      = regexp.MustCompile(`^php.*fpm.*\.log$`)
	fpmLogDirRe   = regexp.MustCompile(`^php.*fpm`)
	fpmMaxChildRe = regexp.MustCompile(`\[pool ([^\]]+)\] server reached (?:pm\.)?max_children setting \(([0-9]+)\)`)
	fpmTimeRe     = regexp.MustCompile(`^\[([0-9]{2}-[A-Za-z]{3}-[0-9]{4} [0-9]{2}:[0-9]{2}:[0-9]{2})`)
	fpmPoolProcRe = regexp.MustCompile(`^php-fpm: pool (\S+)`)
)

// fpmRecent is how far back a max_children warning still counts.
const fpmRecent = 24 * time.Hour

type fpmPool struct {
	name, pm, listen, conf string
	maxChildren            int
	workers                int
	hits                   int
	lastHit                string
	logEv                  []string
}

// fpmPoolDirs lists PHP-FPM pool directories for Debian/Ubuntu
// (/etc/php/<v>/fpm/pool.d), RHEL (/etc/php-fpm.d), Remi and the official
// docker image (/usr/local/etc/php-fpm.d).
func fpmPoolDirs(env *Env) []string {
	dirs := []string{"/etc/php-fpm.d", "/usr/local/etc/php-fpm.d"}
	if ents, err := env.Files.ReadDir("/etc/php"); err == nil {
		for _, e := range ents {
			dirs = append(dirs, "/etc/php/"+e.Name()+"/fpm/pool.d")
		}
	}
	if ents, err := env.Files.ReadDir("/etc/opt/remi"); err == nil {
		for _, e := range ents {
			dirs = append(dirs, "/etc/opt/remi/"+e.Name()+"/php-fpm.d")
		}
	}
	return dirs
}

func parseFPMPools(b []byte, conf string, pools map[string]*fpmPool) {
	var cur *fpmPool
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == ';' || l[0] == '#' {
			continue
		}
		if strings.HasPrefix(l, "[") && strings.HasSuffix(l, "]") {
			name := strings.TrimSpace(l[1 : len(l)-1])
			cur = nil
			if name != "global" {
				if pools[name] == nil {
					pools[name] = &fpmPool{name: name}
				}
				cur = pools[name]
				cur.conf = conf
			}
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if cur == nil || !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(strings.SplitN(v, ";", 2)[0])
		switch k {
		case "pm":
			cur.pm = v
		case "pm.max_children":
			cur.maxChildren, _ = strconv.Atoi(v)
		case "listen":
			cur.listen = v
		}
	}
}

func fpmLogs(env *Env) []string {
	logs := logsIn(env, "/var/log", fpmLogRe)
	if ents, err := env.Files.ReadDir("/var/log"); err == nil {
		for _, e := range ents {
			if e.IsDir() && fpmLogDirRe.MatchString(e.Name()) {
				logs = append(logs, logsIn(env, "/var/log/"+e.Name(), regexp.MustCompile(`\.log$`))...)
			}
		}
	}
	return dedupe(logs)
}

func collectPHPFPM(_ context.Context, env *Env) *Fact {
	f := newFact("php_fpm")
	pools := map[string]*fpmPool{}
	for _, d := range fpmPoolDirs(env) {
		for _, p := range logsIn(env, d, fpmConfRe) {
			if b, err := env.Files.ReadFile(p); err == nil {
				parseFPMPools(b, p, pools)
			}
		}
	}

	// Workers per pool, from the process titles php-fpm sets.
	masters := 0
	for comm, pids := range processComms(env) {
		if !strings.HasPrefix(comm, "php-fpm") {
			continue
		}
		for _, pid := range pids {
			b, _ := env.Files.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
			title := strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", " "))
			if m := fpmPoolProcRe.FindStringSubmatch(title); m != nil {
				if pools[m[1]] == nil {
					pools[m[1]] = &fpmPool{name: m[1]}
				}
				pools[m[1]].workers++
			} else if strings.Contains(title, "master process") {
				masters++
			}
		}
	}

	// "server reached pm.max_children setting" in the last 24 hours.
	now := env.Now()
	for _, lp := range fpmLogs(env) {
		b, err := env.Files.Tail(lp, 512<<10)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			m := fpmMaxChildRe.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			if tm := fpmTimeRe.FindStringSubmatch(l); tm != nil {
				if t, err := time.ParseInLocation("02-Jan-2006 15:04:05", tm[1], time.Local); err == nil && now.Sub(t) > fpmRecent {
					continue
				}
			}
			p := pools[m[1]]
			if p == nil {
				p = &fpmPool{name: m[1]}
				pools[m[1]] = p
			}
			if p.maxChildren == 0 {
				p.maxChildren, _ = strconv.Atoi(m[2])
			}
			p.hits++
			p.lastHit = strings.TrimSpace(l)
			p.logEv = append(p.logEv, lp+": "+strings.TrimSpace(l))
		}
	}
	if len(pools) == 0 {
		return f
	}

	names := make([]string, 0, len(pools))
	for n := range pools {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		p := pools[n]
		saturated := p.pm != "static" && p.maxChildren > 0 && p.workers >= p.maxChildren
		fields := map[string]any{
			"pool": p.name, "pm": p.pm, "max_children": p.maxChildren, "workers": p.workers,
			"listen": p.listen, "config": p.conf, "max_children_hits": p.hits, "last_hit": p.lastHit,
			"saturated": saturated, "masters": masters,
		}
		ev := []Evidence{{
			Source: "/proc/*/cmdline  [like ps -C php-fpm -o pid,args] and " + orDash(p.conf),
			Excerpt: fmt.Sprintf("pool %s: %d worker(s) running; pm = %s, pm.max_children = %d%s",
				p.name, p.workers, orDash(p.pm), p.maxChildren, map[bool]string{true: " (all in use)", false: ""}[saturated]),
		}}
		if len(p.logEv) > 0 {
			head := ""
			if len(p.logEv) > 5 {
				head = fmt.Sprintf("(%d warnings in the last 24h, last 5)\n", len(p.logEv))
			}
			ev = append(ev, Evidence{Source: "PHP-FPM log", Excerpt: head + strings.Join(p.logEv[max(0, len(p.logEv)-5):], "\n")})
		}
		f.add(fields, ev...)
	}
	return f
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
