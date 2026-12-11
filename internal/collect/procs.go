package collect

import (
	"context"
	"fmt"
	"os"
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

func collectProcesses(ctx context.Context, env *Env) *Fact {
	f := newFact("processes")
	procHidden(env)
	s0 := sampleProcs(env)
	if len(s0) == 0 {
		return f.unavailable("cannot read /proc")
	}
	if err := env.Sleep(ctx, env.CPUSample); err != nil {
		return f.fail(err)
	}
	s1 := sampleProcs(env)
	up := uptime(env)

	type row struct {
		ps  procStat
		cpu float64
	}
	var rows []row
	for pid, b := range s1 {
		a, ok := s0[pid]
		if !ok || pid == env.SelfPID || b.ticks < a.ticks {
			continue
		}
		rows = append(rows, row{b, cpuPct(b.ticks-a.ticks, b.at.Sub(a.at).Seconds())})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].cpu > rows[j].cpu })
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
		}, Evidence{
			Source: fmt.Sprintf("/proc/%d/stat sampled over %.1fs", r.ps.pid, r.ps.at.Sub(s0[r.ps.pid].at).Seconds()),
			Excerpt: fmt.Sprintf("PID     USER      %%CPU  RSS     AGE     COMMAND\n%-7d %-9s %5.1f %-7s %-7s %s",
				r.ps.pid, user, cpu, fmt.Sprintf("%dM", rssMB), humanDuration(age), cmdline),
		})
	}
	return f
}

func collectLoad(_ context.Context, env *Env) *Fact {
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
	f.add(map[string]any{
		"load1": l1, "load5": l5, "load15": l15, "ncpu": n,
		"load1_per_cpu": round1(l1 / float64(n)),
	}, Evidence{Source: "/proc/loadavg", Excerpt: strings.TrimSpace(string(b)) + fmt.Sprintf("   (%d CPUs)", n)})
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
