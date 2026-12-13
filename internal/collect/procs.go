package collect

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// clkTck is USER_HZ; 100 on every mainstream Linux architecture.
const clkTck = 100

type procStat struct {
	pid        int
	comm       string
	ticks      uint64 // utime + stime
	rssPages   uint64
	startTicks uint64
	majflt     uint64    // major page faults so far
	at         time.Time // when this stat was read
}

// parseProcStat parses /proc/<pid>/stat. comm may contain spaces and ')'.
func parseProcStat(s string) (procStat, error) {
	lp, rp := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if lp < 0 || rp < lp {
		return procStat{}, fmt.Errorf("malformed stat: %q", truncate(s, 60))
	}
	pid, err := strconv.Atoi(strings.TrimSpace(s[:lp]))
	if err != nil {
		return procStat{}, err
	}
	rest := strings.Fields(s[rp+1:]) // rest[0] is field 3 (state)
	if len(rest) < 22 {
		return procStat{}, fmt.Errorf("short stat for pid %d", pid)
	}
	return procStat{
		pid:        pid,
		comm:       s[lp+1 : rp],
		majflt:     atou(rest[9]),                   // field 12
		ticks:      atou(rest[11]) + atou(rest[12]), // fields 14, 15
		startTicks: atou(rest[19]),                  // field 22
		rssPages:   atou(rest[21]),                  // field 24
	}, nil
}

// cpuPct converts a tick delta over elapsed seconds to percent of one CPU.
func cpuPct(deltaTicks uint64, elapsedSec float64) float64 {
	if elapsedSec <= 0 {
		return 0
	}
	return float64(deltaTicks) / clkTck / elapsedSec * 100
}

func listPIDs(env *Env) []int {
	ents, err := env.Files.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var pids []int
	for _, e := range ents {
		if pid, err := strconv.Atoi(e.Name()); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

func sampleProcs(env *Env) map[int]procStat {
	out := map[int]procStat{}
	for _, pid := range listPIDs(env) {
		b, err := env.Files.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			continue // process exited
		}
		if ps, err := parseProcStat(string(b)); err == nil {
			// Each process's own read time: a scan of /proc takes a while,
			// and timing every process by the whole scan undercounts it.
			ps.at = env.Now()
			out[pid] = ps
		}
	}
	return out
}

// processComms maps comm -> pids for all running processes.
func processComms(env *Env) map[string][]int {
	out := map[string][]int{}
	for _, pid := range listPIDs(env) {
		b, err := env.Files.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
		if err == nil {
			c := strings.TrimSpace(string(b))
			out[c] = append(out[c], pid)
		}
	}
	return out
}

func userNames(env *Env) map[string]string {
	m := map[string]string{}
	b, _ := env.Files.ReadFile("/etc/passwd")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Split(l, ":"); len(f) > 2 {
			m[f[2]] = f[0]
		}
	}
	return m
}

func procUser(env *Env, pid int, names map[string]string) string {
	b, _ := env.Files.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "Uid:"); ok {
			if f := strings.Fields(v); len(f) > 0 {
				if n, ok := names[f[0]]; ok {
					return n
				}
				return f[0]
			}
		}
	}
	return "?"
}

func uptime(env *Env) float64 {
	b, _ := env.Files.ReadFile("/proc/uptime")
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

// procHidden reports (and records) /proc mounted with hidepid, which hides
// other users' processes from non-root users.
func procHidden(env *Env) {
	b, err := env.Files.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return
	}
	for _, l := range strings.Split(string(b), "\n") {
		left, right, ok := strings.Cut(l, " - ")
		lf, rf := strings.Fields(left), strings.Fields(right)
		if !ok || len(lf) < 5 || lf[4] != "/proc" || len(rf) < 3 {
			continue
		}
		for _, o := range strings.Split(rf[2], ",") {
			if v, ok := strings.CutPrefix(o, "hidepid="); ok && v != "0" && v != "off" && os.Geteuid() != 0 {
				env.vis().limit("processes: /proc is mounted with hidepid=" + v + "; other users' processes are invisible to non-root users")
			}
		}
	}
}

// cpuRow is one process's CPU use over the sample.
type cpuRow struct {
	ps  procStat
	cpu float64 // percent of one CPU
	dur float64 // seconds between the process's own two reads
}

type cpuSample struct {
	rows []cpuRow // busiest first
	err  error
	ok   bool // /proc was readable
}

// sampleCPU measures every process's CPU use over env.CPUSample, once per
// run: the processes and load collectors share it.
func (env *Env) sampleCPU(ctx context.Context) cpuSample {
	env.cpuOnce.Do(func() {
		s0 := sampleProcs(env)
		if len(s0) == 0 {
			return
		}
		env.cpu.ok = true
		if err := env.Sleep(ctx, env.CPUSample); err != nil {
			env.cpu.err = err
			return
		}
		for pid, b := range sampleProcs(env) {
			a, ok := s0[pid]
			if !ok || pid == env.SelfPID || b.ticks < a.ticks {
				continue
			}
			// Each process is timed between its own two reads: a /proc
			// scan takes a while, and the whole scan undercounts it.
			d := b.at.Sub(a.at).Seconds()
			env.cpu.rows = append(env.cpu.rows, cpuRow{b, cpuPct(b.ticks-a.ticks, d), d})
		}
		sort.Slice(env.cpu.rows, func(i, j int) bool { return env.cpu.rows[i].cpu > env.cpu.rows[j].cpu })
	})
	return env.cpu
}

func collectProcesses(ctx context.Context, env *Env) *Fact {
	f := newFact("processes")
	procHidden(env)
	smp := env.sampleCPU(ctx)
	if !smp.ok {
		return f.unavailable("cannot read /proc")
	}
	if smp.err != nil {
		return f.fail(smp.err)
	}
	rows := smp.rows
	up := uptime(env)
	names := userNames(env)
	for _, r := range rows[:min(5, len(rows))] {
		if r.cpu < 1 {
			break
		}
		cmdB, _ := env.Files.ReadFile(fmt.Sprintf("/proc/%d/cmdline", r.ps.pid))
		cmdline := strings.TrimSpace(strings.ReplaceAll(string(cmdB), "\x00", " "))
		if cmdline == "" {
			cmdline = "[" + r.ps.comm + "]"
		}
		cmdline = truncate(cmdline, 200)
		age := up - float64(r.ps.startTicks)/clkTck
		user := procUser(env, r.ps.pid, names)
		rssMB := r.ps.rssPages * 4096 / (1 << 20)
		cpu := round1(r.cpu)
		f.add(map[string]any{
			"pid": r.ps.pid, "comm": r.ps.comm, "cmdline": cmdline, "user": user,
			"cpu_pct": cpu, "rss_mb": rssMB, "age_s": int64(age), "age_h": humanDuration(age),
			"housekeeping": isHousekeeping(cmdline, age),
		}, Evidence{
			Source: fmt.Sprintf("/proc/%d/stat sampled over %.1fs", r.ps.pid, r.dur),
			Excerpt: fmt.Sprintf("PID     USER      %%CPU  RSS     AGE     COMMAND\n%-7d %-9s %5.1f %-7s %-7s %s",
				r.ps.pid, user, cpu, fmt.Sprintf("%dM", rssMB), humanDuration(age), cmdline),
		})
	}
	return f
}

// housekeepingRe matches the distros' own scheduled maintenance jobs, which
// use a full CPU for a while by design: the package metadata refresh (EL's
// dnf-makecache.timer runs "dnf makecache --timer" soon after boot and then
// hourly; Debian/Ubuntu's apt-daily), the man page index and the locate
// database rebuilds, and log rotation (compressing large logs).
var housekeepingRe = regexp.MustCompile(`(?:^|/)(?:dnf|yum)(?:-3)? makecache\b|(?:^|/)apt\.systemd\.daily\b|(?:^|/)apt-get update\b|(?:^|/)unattended-upgrades?\b|(?:^|/)mandb\b|(?:^|/)updatedb(?:\.plocate|\.mlocate)?\b|(?:^|/)logrotate\b`)

// housekeepingMaxAge is how long such a job may use a CPU before it counts
// as runaway: a makecache or mandb stuck for longer is a problem.
const housekeepingMaxAge = 15 * 60

// isHousekeeping reports whether a busy process is a scheduled maintenance
// job of the distro that is still within its normal run time.
func isHousekeeping(cmdline string, ageS float64) bool {
	return ageS < housekeepingMaxAge && housekeepingRe.MatchString(cmdline)
}

// housekeepingPID reports whether pid is such a job (false for pid 0, or
// when its age or command line cannot be read).
func housekeepingPID(env *Env, pid int) bool {
	if pid <= 0 {
		return false
	}
	age, _ := procAge(env, pid)
	cmdB, err := env.Files.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if age < 0 || err != nil {
		return false
	}
	return isHousekeeping(strings.TrimSpace(strings.ReplaceAll(string(cmdB), "\x00", " ")), age)
}

// housekeepingRunning reports whether any process is such a job.
func housekeepingRunning(env *Env) bool {
	for _, pid := range listPIDs(env) {
		if pid != env.SelfPID && housekeepingPID(env, pid) {
			return true
		}
	}
	return false
}

// cpuGroup is the CPU use of all processes with one command name.
type cpuGroup struct {
	comm  string
	n     int
	pid   int // the only pid, when n == 1
	total float64
}

// topCPU groups the sample by command and returns the busiest groups that
// use at least 10% of a CPU (at most three): load is often many processes
// that are each modest, like six `yes` at 33% on two CPUs, which no
// single-process check sees.
func topCPU(rows []cpuRow) []cpuGroup {
	by := map[string]*cpuGroup{}
	for _, r := range rows {
		g := by[r.ps.comm]
		if g == nil {
			g = &cpuGroup{comm: r.ps.comm, pid: r.ps.pid}
			by[r.ps.comm] = g
		}
		g.n++
		g.total += r.cpu
	}
	var gs []cpuGroup
	for _, g := range by {
		if g.total >= 10 {
			gs = append(gs, *g)
		}
	}
	sort.Slice(gs, func(i, j int) bool {
		if gs[i].total != gs[j].total {
			return gs[i].total > gs[j].total
		}
		return gs[i].comm < gs[j].comm
	})
	return gs[:min(3, len(gs))]
}

func (g cpuGroup) String() string {
	if g.n == 1 {
		return fmt.Sprintf("%s (pid %d), ~%.0f%% CPU", g.comm, g.pid, g.total)
	}
	return fmt.Sprintf("%s x%d, ~%.0f%% CPU total", g.comm, g.n, g.total)
}

func collectLoad(ctx context.Context, env *Env) *Fact {
	f := newFact("load")
	b, err := env.Files.ReadFile("/proc/loadavg")
	if err != nil {
		return f.fail(err)
	}
	fs := strings.Fields(string(b))
	if len(fs) < 3 {
		return f.fail(fmt.Errorf("malformed /proc/loadavg"))
	}
	l1, _ := strconv.ParseFloat(fs[0], 64)
	l5, _ := strconv.ParseFloat(fs[1], 64)
	l15, _ := strconv.ParseFloat(fs[2], 64)
	n := onlineCPUs(env)
	evs := []Evidence{{Source: "/proc/loadavg", Excerpt: strings.TrimSpace(string(b)) + fmt.Sprintf("   (%d CPUs)", n)}}
	// Who is busy: the shared process sample, grouped by command.
	var top []string
	if smp := env.sampleCPU(ctx); smp.ok && smp.err == nil {
		gs := topCPU(smp.rows)
		var lines []string
		for _, g := range gs {
			top = append(top, g.String())
			lines = append(lines, fmt.Sprintf("%-16s %3d process(es)  %6.1f%% CPU", g.comm, g.n, g.total))
		}
		if len(lines) > 0 {
			evs = append(evs, Evidence{
				Source:  fmt.Sprintf("/proc/*/stat sampled over %.0fs, grouped by command", env.CPUSample.Seconds()),
				Excerpt: "COMMAND          PROCESSES       CPU (100% = one CPU)\n" + strings.Join(lines, "\n"),
			})
		}
	}
	f.add(map[string]any{
		"load1": l1, "load5": l5, "load15": l15, "ncpu": n,
		"load1_per_cpu": round1(l1 / float64(n)),
		"top_cpu":       strings.Join(top, "; "),
	}, evs...)
	return f
}

// onlineCPUs counts the host's online CPUs from /proc/stat (one "cpuN" line
// each), the CPUs /proc/loadavg is measured over. runtime.NumCPU counts
// only this process's affinity mask (taskset, a cpuset, CPUAffinity=), so a
// pinned onduty would divide the whole host's load by too few CPUs.
func onlineCPUs(env *Env) int {
	n := 0
	if b, err := env.Files.ReadFile("/proc/stat"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if len(l) > 3 && strings.HasPrefix(l, "cpu") && l[3] >= '0' && l[3] <= '9' {
				n++
			}
		}
	}
	if n == 0 {
		return runtime.NumCPU()
	}
	return n
}
