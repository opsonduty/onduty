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
//
// Which cgroup the kill was in comes from the line before it. Linux 4.19+:
//
//	oom-kill:constraint=CONSTRAINT_MEMCG,...,oom_memcg=/system.slice/docker-<id>.scope,task_memcg=/system.slice/docker-<id>.scope,task=nginx,pid=869600,uid=0
//
// Older kernels:
//
//	Task in /docker/<id> killed as a result of limit of /docker/<id>
//
// The cgroup that counts is the one whose limit was hit (oom_memcg, "limit
// of"), not the one the task was in: when the whole machine ran out
// (global_oom, no oom_memcg) a process in a container is the host's problem.
var (
	oomKilledRe = regexp.MustCompile(`Killed process (\d+) \(([^)]+)\)`)
	oomHeaderRe = regexp.MustCompile(`(?i)(memory cgroup )?out of memory: Kill process (\d+) \(`)
	oomInfoRe   = regexp.MustCompile(`oom-kill:(\S+)`)
	oomTaskInRe = regexp.MustCompile(`Task in (\S+) killed as a result of limit of (\S+)`)
	oomGroupRe  = regexp.MustCompile(`Tasks in (\S+) are going to be killed due to memory\.oom\.group`)
	// A container's cgroup: docker-<id>.scope (systemd driver), /docker/<id>
	// (cgroupfs), and the same id under podman (libpod-), containerd and CRI-O.
	containerCgRe = regexp.MustCompile(`(?:^|/)(docker|libpod|cri-containerd|crio)?-?([0-9a-f]{64})(?:\.scope)?(?:/|$)`)
)

type oomEvent struct {
	pid, process, line string
	memcg              bool   // killed for a memory cgroup limit
	cgroup             string // the cgroup whose memory limit was hit; "" for the whole machine
	// cut: a memory cgroup kill whose oom-kill: line is older than the
	// part of the kernel log that was read, so its cgroup is unknown.
	cut bool
}

func parseOOMLines(log string) []oomEvent {
	var out []oomEvent
	// Kernels that log oom-kill: lines log one per OOM; a memcg kill seen
	// before any of them lost its line to the start of the read window.
	hasInfo := oomInfoRe.MatchString(log) || oomTaskInRe.MatchString(log)
	seen := false
	memcg := map[string]bool{}  // pid -> old-style header said memory cgroup
	cgOf := map[string]string{} // pid -> oom_memcg from the oom-kill: line
	// The cgroup of the last memcg OOM: a second process killed in the same
	// OOM (an oom.group member, or a kill the kernel logged without its own
	// oom-kill: line) belongs to it. Old kernels: "Task in ... limit of".
	lastMemcg := ""
	for _, l := range strings.Split(log, "\n") {
		if m := oomInfoRe.FindStringSubmatch(l); m != nil {
			seen = true
			kv := map[string]string{}
			for _, p := range strings.Split(m[1], ",") {
				if k, v, ok := strings.Cut(p, "="); ok {
					kv[k] = v
				}
			}
			if kv["pid"] != "" {
				cgOf[kv["pid"]] = kv["oom_memcg"]
			}
			lastMemcg = kv["oom_memcg"]
			continue
		}
		if m := oomTaskInRe.FindStringSubmatch(l); m != nil {
			seen = true
			lastMemcg = m[2]
			continue
		}
		if m := oomGroupRe.FindStringSubmatch(l); m != nil {
			lastMemcg = m[1]
			continue
		}
		if m := oomHeaderRe.FindStringSubmatch(l); m != nil {
			memcg[m[2]] = m[1] != ""
			continue
		}
		if m := oomKilledRe.FindStringSubmatch(l); m != nil {
			mc := strings.Contains(strings.ToLower(l), "memory cgroup out of memory") || memcg[m[1]]
			cg, ok := cgOf[m[1]]
			if !ok && mc {
				cg = lastMemcg
			}
			delete(memcg, m[1])
			delete(cgOf, m[1])
			out = append(out, oomEvent{pid: m[1], process: m[2], line: strings.TrimSpace(l), memcg: mc, cgroup: cg, cut: mc && !ok && hasInfo && !seen})
		}
	}
	return out
}

// containers attributes cgroups to containers other than the one onduty
// runs in: a kill inside a container on this host is that container's
// problem, not the host's.
type containers struct {
	env   *Env
	self  map[string]bool // ids of the container(s) onduty itself runs in
	names map[string]string
	asked bool
}

func newContainers(env *Env) *containers {
	c := &containers{env: env, self: map[string]bool{}}
	for _, p := range []string{"/proc/self/cgroup", "/proc/1/cgroup"} {
		if b, err := env.Files.ReadFile(p); err == nil {
			for _, m := range containerCgRe.FindAllStringSubmatch(string(b), -1) {
				c.self[m[2]] = true
			}
		}
	}
	if b, err := env.Files.ReadFile("/proc/sys/kernel/hostname"); err == nil {
		if h := strings.TrimSpace(string(b)); len(h) == 12 && strings.Trim(h, "0123456789abcdef") == "" {
			c.self[h] = true // Docker names a container's host after its short id
		}
	}
	return c
}

// of returns the container id for cgroup cg, or "" when cg is the host's
// own (a systemd service, a user session, or the container onduty is in).
func (c *containers) of(cg string) (id, engine string) {
	m := containerCgRe.FindStringSubmatch(cg)
	if m == nil || c.self[m[2]] || c.self[m[2][:12]] {
		return "", ""
	}
	engine = map[string]string{"": "docker", "docker": "docker", "libpod": "podman", "cri-containerd": "containerd", "crio": "cri-o"}[m[1]]
	if strings.Contains(cg, "kubepods") {
		engine = "kubernetes"
	}
	return m[2], engine
}

// name asks Docker for the container's name, once; "" when the socket is
// not readable as this user or docker is not installed.
func (c *containers) name(ctx context.Context, id string) string {
	if !c.asked {
		c.asked = true
		c.names = map[string]string{}
		res, err := c.env.Runner.Run(ctx, "docker", "ps", "-a", "--no-trunc", "--format", "{{.ID}} {{.Names}}")
		if err == nil && res.ExitCode == 0 {
			for _, l := range strings.Split(res.Stdout, "\n") {
				if id, n, ok := strings.Cut(strings.TrimSpace(l), " "); ok {
					c.names[id] = n
				}
			}
		}
	}
	return c.names[id]
}

// containerFields fills the container attribution of an OOM record.
func (c *containers) fields(ctx context.Context, cg string, fields map[string]any) {
	id, engine := c.of(cg)
	fields["in_container"] = id != ""
	fields["container"] = ""
	fields["container_name"] = ""
	fields["container_engine"] = engine
	if id != "" {
		fields["container"] = id[:12]
		if engine == "docker" {
			fields["container_name"] = c.name(ctx, id)
		}
	}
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

	ctrs := newContainers(env)

	// 1. Kernel log: names the killed process.
	if res, err := kernelLog(ctx, env); err != nil {
		notes = append(notes, "kernel log unavailable: "+err.Error())
	} else {
		// One record per process and container: nginx killed in a container
		// and nginx killed on the host are different problems.
		type key struct{ process, container string }
		byProc := map[key][]oomEvent{}
		var order []key
		cut := 0
		for _, e := range parseOOMLines(res.Stdout) {
			if e.cut {
				cut++
				continue
			}
			id, _ := ctrs.of(e.cgroup)
			k := key{e.process, id}
			if _, ok := byProc[k]; !ok {
				order = append(order, k)
			}
			byProc[k] = append(byProc[k], e)
		}
		if cut > 0 {
			env.vis().limit(fmt.Sprintf("kernel log: %d OOM kill(s) at a memory cgroup limit are older than the part of the kernel log read, so whose limit (a container's or the host's) is unknown; not counted", cut))
		}
		for _, k := range order {
			evs := byProc[k]
			last := evs[len(evs)-1]
			var lines []string
			for _, e := range evs[max(0, len(evs)-3):] {
				lines = append(lines, e.line)
			}
			fields := map[string]any{
				"source": "kernel", "process": k.process, "pid": last.pid, "count": len(evs),
				"cgroup": last.cgroup, "unit": "", "memory_limit": "", "line": last.line,
				"cgroup_limit": last.memcg,
			}
			ctrs.fields(ctx, last.cgroup, fields)
			f.add(fields, Evidence{Source: res.Cmd + "  | grep 'Killed process'", Excerpt: strings.Join(lines, "\n")})
		}
	}

	// 2. cgroup v2 memory.events: works inside containers and names the service.
	walked, err := walkCgroupOOM(ctx, env, ctrs, f)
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
func walkCgroupOOM(ctx context.Context, env *Env, ctrs *containers, f *Fact) (int, error) {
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
		fields := map[string]any{
			"source": "cgroup", "process": "", "pid": "", "count": h.kills,
			"cgroup": h.cg, "unit": unit, "memory_limit": limitH, "line": "",
			"cgroup_limit": limitH != "unlimited",
		}
		ctrs.fields(ctx, h.cg, fields)
		if fields["in_container"] == true {
			fields["unit"] = "" // docker-<id>.scope says nothing the container id does not
		}
		f.add(fields, ev)
	}
	return read, nil
}
