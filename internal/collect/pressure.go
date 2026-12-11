package collect

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Memory pressure without an OOM kill: thrashing. The working set does not
// fit, so the kernel keeps dropping pages that are needed again moments
// later and reads them back (refaults), and processes block on major page
// faults. Nothing is killed, because file pages can always be dropped, but
// everything slows down.
//
// Three signals, all sampled over one window so that history (a big read
// at boot, a backup last night) does not count:
//
//   - PSI, /proc/pressure/memory and each cgroup's memory.pressure: the
//     share of the window in which some task stalled on memory ("some
//     total=" is cumulative microseconds).
//   - refaults, workingset_refault_* in /proc/vmstat and memory.stat: pages
//     read back soon after they were evicted.
//   - major faults: pgmajfault (system, cgroup) and field 12 of
//     /proc/<pid>/stat, to name the process that waits the most.
//
// PSI alone is not enough: random refaults from fast storage barely count
// as stalls, and kernels may boot with PSI off (RHEL 8: psi=1 needed). So a
// record has all three, and the playbook decides.

// psiLine is one line of a pressure file.
type psiLine struct {
	avg10, avg60 float64
	total        uint64 // microseconds
}

// parsePSI parses "some avg10=1.42 avg60=0.51 avg300=0.12 total=532592".
func parsePSI(b []byte) (some, full psiLine, ok bool) {
	for _, l := range strings.Split(string(b), "\n") {
		fs := strings.Fields(l)
		if len(fs) < 2 {
			continue
		}
		var p psiLine
		for _, kv := range fs[1:] {
			k, v, _ := strings.Cut(kv, "=")
			switch k {
			case "avg10":
				p.avg10, _ = strconv.ParseFloat(v, 64)
			case "avg60":
				p.avg60, _ = strconv.ParseFloat(v, 64)
			case "total":
				p.total = atou(v)
			}
		}
		switch fs[0] {
		case "some":
			some, ok = p, true
		case "full":
			full = p
		}
	}
	return
}

// memCounters is one reading of a scope's memory pressure.
type memCounters struct {
	psi        bool
	some, full psiLine
	refaults   uint64
	majfaults  uint64
	psiText    string
}

// readCounters reads a scope's pressure file and its stat file (vmstat or
// memory.stat, both "key value" lines).
func readCounters(env *Env, pressure, stat string) (memCounters, bool) {
	var c memCounters
	b, err := env.Files.ReadFile(stat)
	if err != nil {
		return c, false
	}
	kv := parseKV(b)
	c.refaults = kv["workingset_refault_anon"] + kv["workingset_refault_file"] + kv["workingset_refault"]
	c.majfaults = kv["pgmajfault"]
	if b, err := env.Files.ReadFile(pressure); err == nil {
		c.some, c.full, c.psi = parsePSI(b)
		c.psiText = strings.TrimSpace(string(b))
	}
	return c, true
}

type pressureScope struct {
	cgroup         string // "" for the whole machine
	pressure, stat string
	limit          string // memory.max, raw
	a, b           memCounters
}

func (s *pressureScope) rates(sec float64) (stall, full float64, refaults, majfaults int) {
	if s.a.psi && s.b.psi && s.b.some.total >= s.a.some.total {
		stall = float64(s.b.some.total-s.a.some.total) / 1e6 / sec * 100
		full = float64(s.b.full.total-s.a.full.total) / 1e6 / sec * 100
	}
	if s.b.refaults >= s.a.refaults {
		refaults = int(float64(s.b.refaults-s.a.refaults) / sec)
	}
	if s.b.majfaults >= s.a.majfaults {
		majfaults = int(float64(s.b.majfaults-s.a.majfaults) / sec)
	}
	return min(stall, 100), min(full, 100), refaults, majfaults
}

// pressureCgroups lists the cgroups with a memory.pressure file, down to a
// fixed depth. The root (/sys/fs/cgroup itself) is the whole machine on a
// host, and is left out there: /proc/pressure/memory already says it. In a
// container with its own cgroup namespace (onduty's /proc/self/cgroup is
// "0::/") the root is the container, a scope of its own.
func pressureCgroups(env *Env) []*pressureScope {
	const root = "/sys/fs/cgroup"
	if !env.Files.Exists(root + "/cgroup.controllers") {
		return nil
	}
	ownRoot := false
	if b, err := env.Files.ReadFile("/proc/self/cgroup"); err == nil {
		ownRoot = strings.TrimSpace(string(b)) == "0::/"
	}
	var out []*pressureScope
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		cg := strings.TrimPrefix(dir, root)
		if cg == "" {
			cg = "/"
		}
		if (cg != "/" || ownRoot) && env.Files.Exists(dir+"/memory.pressure") {
			lim, _ := env.Files.ReadFile(dir + "/memory.max")
			out = append(out, &pressureScope{cgroup: cg, pressure: dir + "/memory.pressure", stat: dir + "/memory.stat", limit: strings.TrimSpace(string(lim))})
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
	walk(root, 4)
	return out
}

// procCgroup returns a process's cgroup v2 path ("0::/path"), "" if unknown.
func procCgroup(env *Env, pid int) string {
	b, err := env.Files.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		if p, ok := strings.CutPrefix(l, "0::"); ok {
			return strings.TrimSpace(p)
		}
	}
	return ""
}

// inCgroup says whether cgroup path p is cg or below it.
func inCgroup(p, cg string) bool {
	return cg == "" || cg == "/" || p == cg || strings.HasPrefix(p, strings.TrimSuffix(cg, "/")+"/")
}

type faultRow struct {
	ps     procStat
	perSec int
	cgroup string
}

func collectMemoryPressure(ctx context.Context, env *Env) *Fact {
	f := newFact("memory_pressure")
	scopes := []*pressureScope{{pressure: "/proc/pressure/memory", stat: "/proc/vmstat"}}
	scopes = append(scopes, pressureCgroups(env)...)

	// First reading.
	var live []*pressureScope
	for _, s := range scopes {
		if c, ok := readCounters(env, s.pressure, s.stat); ok {
			s.a = c
			live = append(live, s)
		}
	}
	if len(live) == 0 || live[0].cgroup != "" {
		return f.unavailable("cannot read /proc/vmstat")
	}
	if !live[0].a.psi {
		env.vis().limit("memory pressure: /proc/pressure/memory is missing (kernel without PSI, or booted without psi=1 as on RHEL 8); memory stalls are not measured, only refaults and major faults")
	}
	p0 := sampleProcs(env)
	start := env.Now()
	window := env.CPUSample
	if window <= 0 {
		window = 2 * time.Second
	}
	if err := env.Sleep(ctx, window); err != nil {
		return f.fail(err)
	}
	// Second reading.
	for _, s := range live {
		s.b, _ = readCounters(env, s.pressure, s.stat)
	}
	p1 := sampleProcs(env)
	sec := env.Now().Sub(start).Seconds()
	if sec <= 0 {
		sec = window.Seconds() // a fake clock in tests
	}

	// Major faults per process over the window, most first.
	var rows []faultRow
	for pid, b := range p1 {
		a, ok := p0[pid]
		if !ok || pid == env.SelfPID || b.majflt <= a.majflt || b.startTicks != a.startTicks {
			continue
		}
		rows = append(rows, faultRow{ps: b, perSec: int(float64(b.majflt-a.majflt) / sec)})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].perSec != rows[j].perSec {
			return rows[i].perSec > rows[j].perSec
		}
		return rows[i].ps.pid < rows[j].ps.pid
	})
	rows = rows[:min(len(rows), 20)]
	for i := range rows {
		rows[i].cgroup = procCgroup(env, rows[i].ps.pid)
	}

	type rec struct {
		s                   *pressureScope
		stall, full         float64
		refaults, majfaults int
		top                 *faultRow
		depth               int
	}
	var recs []*rec
	for _, s := range live {
		r := &rec{s: s}
		r.stall, r.full, r.refaults, r.majfaults = s.rates(sec)
		for i := range rows {
			if rows[i].perSec > 0 && (s.cgroup == "" || inCgroup(rows[i].cgroup, s.cgroup)) {
				r.top = &rows[i]
				break
			}
		}
		if s.cgroup != "" {
			r.depth = strings.Count(strings.Trim(s.cgroup, "/"), "/") + 1
			if s.cgroup == "/" {
				r.depth = 0
			}
			// A cgroup with nothing going on is not worth a record.
			if r.refaults == 0 && r.majfaults == 0 && r.stall < 1 {
				continue
			}
		} else {
			r.depth = -1
		}
		recs = append(recs, r)
	}
	// The pressure of a cgroup is also its parents' (and the machine's):
	// when a deeper scope accounts for most of a shallower one's refaults
	// and stall, report only the deeper one, which names the culprit.
	explains := func(in, out *rec) bool {
		if in.depth <= out.depth {
			return false
		}
		if out.s.cgroup != "" && !inCgroup(in.s.cgroup, out.s.cgroup) {
			return false
		}
		return float64(in.refaults) >= 0.5*float64(out.refaults) && in.stall >= 0.5*out.stall
	}
	ctrs := newContainers(env)
	sysHeadroom := 100
	if b, err := env.Files.ReadFile("/proc/meminfo"); err == nil {
		if m := parseKV(b); m["MemTotal"] > 0 {
			sysHeadroom = 100 - ceilPct(m["MemTotal"]-min(m["MemAvailable"], m["MemTotal"]), m["MemTotal"])
		}
	}
	for _, r := range recs {
		dropped := false
		for _, o := range recs {
			if o != r && (o.refaults > 0 || o.stall >= 1) && explains(o, r) {
				dropped = true
				break
			}
		}
		if dropped {
			continue
		}
		s := r.s
		scope, unit, limitH := "the whole machine", "", ""
		if s.cgroup != "" {
			scope = "cgroup " + s.cgroup
			if b := path.Base(s.cgroup); strings.HasSuffix(b, ".service") || strings.HasSuffix(b, ".scope") {
				unit = b
			}
			if s.limit != "" && s.limit != "max" {
				limitH = humanBytes(atou(s.limit))
			}
			if s.cgroup == "/" {
				scope = "this container"
			} else if id, engine := ctrs.of(s.cgroup); id != "" {
				scope = engine + " container " + id[:12]
				if engine == "docker" {
					if name, _ := ctrs.name(ctx, id); name != "" {
						scope = "docker container " + name + " (" + id[:12] + ")"
					}
				}
				unit = ""
			}
			if limitH != "" {
				scope += " (memory limit " + limitH + ")"
			}
		}
		// Headroom: how much memory the scope still has. Refaults mean
		// thrashing only when it has none left (a cgroup at its limit, a
		// machine with little MemAvailable); with room to spare they are
		// page-cache churn (builds, big reads, backups) and cost nothing.
		headroom, headroomSrc := sysHeadroom, "/proc/meminfo: MemAvailable / MemTotal"
		if lim := atou(s.limit); lim > 0 && s.limit != "max" {
			if cur, err := env.Files.ReadFile(path.Dir(s.pressure) + "/memory.current"); err == nil {
				used := atou(strings.TrimSpace(string(cur)))
				headroom = 100 - ceilPct(min(used, lim), lim)
				headroomSrc = fmt.Sprintf("memory.current %s of memory.max %s", humanBytes(used), humanBytes(lim))
			}
		}
		fields := map[string]any{
			"headroom_pct": headroom,
			"scope":        scope, "cgroup": s.cgroup, "unit": unit, "memory_limit": limitH, "pressure_file": s.pressure,
			"psi": s.a.psi, "stall_pct": round1(r.stall), "full_stall_pct": round1(r.full),
			"psi_some_avg10": s.b.some.avg10, "psi_some_avg60": s.b.some.avg60,
			"refaults_per_s": r.refaults, "majfaults_per_s": r.majfaults,
			"top_process": "", "top_pid": 0, "top_majfaults_per_s": 0, "top_rss_mb": uint64(0),
			"window_s": round1(sec),
		}
		if r.top != nil {
			fields["top_process"] = r.top.ps.comm
			fields["top_pid"] = r.top.ps.pid
			fields["top_majfaults_per_s"] = r.top.perSec
			fields["top_rss_mb"] = r.top.ps.rssPages * 4096 / (1 << 20)
		}
		evs := []Evidence{{
			Source: fmt.Sprintf("%s + %s, sampled over %.1fs", s.pressure, path.Base(s.stat), sec),
			Excerpt: fmt.Sprintf("%s\nrefaults (workingset_refault_*): %d -> %d, %d/s\nmajor faults (pgmajfault): %d -> %d, %d/s\nmemory stall (PSI some) over the window: %.1f%%\nmemory left: %d%% (%s)",
				orNone(s.b.psiText, "(no PSI: "+s.pressure+" missing)"), s.a.refaults, s.b.refaults, r.refaults, s.a.majfaults, s.b.majfaults, r.majfaults, r.stall, headroom, headroomSrc),
		}}
		var lines []string
		for _, fr := range rows {
			if fr.perSec > 0 && (s.cgroup == "" || inCgroup(fr.cgroup, s.cgroup)) && len(lines) < 5 {
				lines = append(lines, fmt.Sprintf("%-7d %-16s %8d %7dM", fr.ps.pid, fr.ps.comm, fr.perSec, fr.ps.rssPages*4096/(1<<20)))
			}
		}
		if len(lines) > 0 {
			evs = append(evs, Evidence{
				Source:  fmt.Sprintf("/proc/*/stat (majflt) sampled over %.1fs", sec),
				Excerpt: "PID     COMMAND          MAJFLT/s     RSS\n" + strings.Join(lines, "\n"),
			})
		}
		f.add(fields, evs...)
	}
	sort.SliceStable(f.Records, func(i, j int) bool {
		return f.Records[i].Fields["refaults_per_s"].(int) > f.Records[j].Fields["refaults_per_s"].(int)
	})
	return f
}

func orNone(s, none string) string {
	if s == "" {
		return none
	}
	return s
}
