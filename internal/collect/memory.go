package collect

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

func collectMemory(_ context.Context, env *Env) *Fact {
	f := newFact("memory")
	b, err := env.Files.ReadFile("/proc/meminfo")
	if err != nil {
		return f.fail(err)
	}
	m := parseKV(b) // values in kB
	total, avail := m["MemTotal"], m["MemAvailable"]
	swapTotal, swapFree := m["SwapTotal"], m["SwapFree"]
	f.add(map[string]any{
		"mem_total_mb":      total / 1024,
		"mem_available_mb":  avail / 1024,
		"mem_available_pct": 100 - ceilPct(total-avail, total),
		"swap_total_mb":     swapTotal / 1024,
		"swap_used_pct":     ceilPct(swapTotal-swapFree, swapTotal),
	}, Evidence{
		Source:  "/proc/meminfo",
		Excerpt: fmt.Sprintf("MemTotal: %d kB\nMemAvailable: %d kB\nSwapTotal: %d kB\nSwapFree: %d kB", total, avail, swapTotal, swapFree),
	})
	return f
}

// Kernel OOM-killer lines. Linux 5.0+ logs one line per kill:
//
//	Out of memory: Killed process 1234 (java) total-vm:...
//	Memory cgroup out of memory: Killed process 99 (tail) ...
//
// Older kernels (CentOS/CloudLinux 7, Ubuntu 18.04) log two:
//
//	Memory cgroup out of memory: Kill process 99 (tail) score 1000 or sacrifice child
//	Killed process 99 (tail) total-vm:...
//
// "Killed process" is in both, once per kill; the old "Kill process" header
// says whether it was a memory cgroup limit.
var (
	oomKilledRe = regexp.MustCompile(`Killed process (\d+) \(([^)]+)\)`)
	oomHeaderRe = regexp.MustCompile(`(?i)(memory cgroup )?out of memory: Kill process (\d+) \(`)
)

type oomEvent struct {
	pid, process, line string
	memcg              bool // killed for a memory cgroup limit
}

func parseOOMLines(log string) []oomEvent {
	var out []oomEvent
	memcg := map[string]bool{} // pid -> old-style header said memory cgroup
	for _, l := range strings.Split(log, "\n") {
		if m := oomHeaderRe.FindStringSubmatch(l); m != nil {
			memcg[m[2]] = m[1] != ""
			continue
		}
		if m := oomKilledRe.FindStringSubmatch(l); m != nil {
			mc := strings.Contains(strings.ToLower(l), "memory cgroup out of memory") || memcg[m[1]]
			delete(memcg, m[1])
			out = append(out, oomEvent{pid: m[1], process: m[2], line: strings.TrimSpace(l), memcg: mc})
		}
	}
	return out
}

// kernelLog returns the current boot's kernel log from journald, falling back to dmesg.
func kernelLog(ctx context.Context, env *Env) (Result, error) {
	res, err := env.Runner.Run(ctx, "journalctl", "-k", "-b", "--no-pager", "-o", "short-iso", "-n", "5000")
	if err == nil && res.ExitCode == 0 && !journalLimited(env, res) &&
		strings.TrimSpace(res.Stdout) != "" && !strings.Contains(res.Stdout, "No entries") {
		noteTruncated(env, res)
		return res, nil
	}
	res, err = env.Runner.Run(ctx, "dmesg", "-T")
	if err != nil {
		return res, err
	}
	if res.ExitCode != 0 {
		if strings.Contains(res.Stderr, "not permitted") {
			env.vis().limit("kernel log: dmesg is not permitted (needs root or CAP_SYSLOG when kernel.dmesg_restrict=1); OOM kills are seen only through cgroup counters, without process names")
		}
		return res, fmt.Errorf("%s: exit %d: %s", res.Cmd, res.ExitCode, strings.TrimSpace(res.Stderr))
	}
	noteTruncated(env, res)
	return res, nil
}

// noteTruncated says when only the newest part of a kernel log was read:
// older OOM kills in this boot may be missing from the count.
func noteTruncated(env *Env, res Result) {
	if res.Truncated {
		env.vis().limit("kernel log: " + res.Cmd + " printed more than the output cap; only its newest part was read (older OOM kills may not be counted)")
	}
}

func collectOOMKills(ctx context.Context, env *Env) *Fact {
	f := newFact("oom_kills")
	var notes []string

	// 1. Kernel log: names the killed process.
	if res, err := kernelLog(ctx, env); err != nil {
		notes = append(notes, "kernel log unavailable: "+err.Error())
	} else {
		byProc := map[string][]oomEvent{}
		var order []string
		for _, e := range parseOOMLines(res.Stdout) {
			if _, ok := byProc[e.process]; !ok {
				order = append(order, e.process)
			}
			byProc[e.process] = append(byProc[e.process], e)
		}
		for _, p := range order {
			evs := byProc[p]
			last := evs[len(evs)-1]
			var lines []string
			for _, e := range evs[max(0, len(evs)-3):] {
				lines = append(lines, e.line)
			}
			f.add(map[string]any{
				"source": "kernel", "process": p, "pid": last.pid, "count": len(evs),
				"cgroup": "", "unit": "", "memory_limit": "", "line": last.line,
				"cgroup_limit": last.memcg,
			}, Evidence{Source: res.Cmd + "  | grep 'Killed process'", Excerpt: strings.Join(lines, "\n")})
		}
	}

	// 2. cgroup v2 memory.events: works inside containers and names the service.
	walked, err := walkCgroupOOM(env, f)
	if err != nil {
		notes = append(notes, "cgroup memory.events unavailable: "+err.Error())
	} else if walked == 0 {
		notes = append(notes, "no cgroup v2 memory.events found")
	}
	if len(f.Records) == 0 && len(notes) == 2 {
		return f.unavailable("%s", strings.Join(notes, "; "))
	}
	f.Note = strings.Join(notes, "; ")
	return f
}

// walkCgroupOOM reads memory.events(.local) for every cgroup up to a fixed
// depth and records those with oom_kill > 0. Returns how many were read.
func walkCgroupOOM(env *Env, f *Fact) (int, error) {
	const root = "/sys/fs/cgroup"
	if !env.Files.Exists(root + "/cgroup.controllers") {
		return 0, errors.New("not cgroup v2")
	}
	type hit struct {
		cg            string
		kills         uint64
		file, excerpt string
		limit         string
	}
	var hits []hit
	read := 0
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		file := dir + "/memory.events.local"
		b, err := env.Files.ReadFile(file)
		if err != nil {
			file = dir + "/memory.events"
			b, err = env.Files.ReadFile(file)
		}
		if err == nil {
			read++
			if k := parseKV(b)["oom_kill"]; k > 0 {
				cg := strings.TrimPrefix(dir, root)
				if cg == "" {
					cg = "/"
				}
				lim, _ := env.Files.ReadFile(dir + "/memory.max")
				hits = append(hits, hit{cg: cg, kills: k, file: file, excerpt: strings.TrimSpace(string(b)), limit: strings.TrimSpace(string(lim))})
			}
		}
		if depth == 0 {
			return
		}
		ents, err := env.Files.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range ents {
			if e.IsDir() {
				walk(dir+"/"+e.Name(), depth-1)
			}
		}
	}
	walk(root, 5)
	sort.Slice(hits, func(i, j int) bool { return hits[i].kills > hits[j].kills })
	for _, h := range hits {
		unit := ""
		if b := path.Base(h.cg); strings.HasSuffix(b, ".service") || strings.HasSuffix(b, ".scope") {
			unit = b
		}
		limitH := "unlimited"
		if h.limit != "" && h.limit != "max" {
			limitH = humanBytes(atou(h.limit))
		}
		ev := Evidence{Source: h.file, Excerpt: h.excerpt}
		if h.limit != "" {
			ev.Excerpt += fmt.Sprintf("\n(%s/memory.max = %s)", path.Dir(h.file), h.limit)
		}
		f.add(map[string]any{
			"source": "cgroup", "process": "", "pid": "", "count": h.kills,
			"cgroup": h.cg, "unit": unit, "memory_limit": limitH, "line": "",
			"cgroup_limit": limitH != "unlimited",
		}, ev)
	}
	return read, nil
}
