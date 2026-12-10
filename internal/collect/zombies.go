package collect

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// procState parses the state (field 3) and ppid (field 4) of /proc/<pid>/stat.
func procState(s string) (state string, ppid int, ok bool) {
	rp := strings.LastIndexByte(s, ')')
	if rp < 0 {
		return "", 0, false
	}
	f := strings.Fields(s[rp+1:])
	if len(f) < 2 {
		return "", 0, false
	}
	ppid, err := strconv.Atoi(f[1])
	return f[0], ppid, err == nil
}

// zombieInits are PID 1 programs that reap orphans.
var zombieInits = map[string]bool{"systemd": true, "init": true, "tini": true, "dumb-init": true, "runit": true, "s6-svscan": true, "openrc-init": true, "catatonit": true, "docker-init": true}

// collectZombies groups zombie (defunct) processes by the parent that has
// not reaped them. A zombie holds no memory, only a PID: a few are harmless,
// a growing number means the parent never calls wait() and will eventually
// exhaust the PID space.
func collectZombies(_ context.Context, env *Env) *Fact {
	f := newFact("zombies")
	type zomb struct {
		pid  int
		comm string
	}
	byParent := map[int][]zomb{}
	total := 0
	for _, pid := range listPIDs(env) {
		b, err := env.Files.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			continue
		}
		st, ppid, ok := procState(string(b))
		if !ok || st != "Z" {
			continue
		}
		ps, _ := parseProcStat(string(b))
		total++
		byParent[ppid] = append(byParent[ppid], zomb{pid, ps.comm})
	}
	if total == 0 {
		return f
	}
	pidMax := 32768
	if b, err := env.Files.ReadFile("/proc/sys/kernel/pid_max"); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && n > 0 {
			pidMax = n
		}
	}
	up := uptime(env)
	parents := make([]int, 0, len(byParent))
	for p := range byParent {
		parents = append(parents, p)
	}
	sort.Slice(parents, func(i, j int) bool { return len(byParent[parents[i]]) > len(byParent[parents[j]]) })
	for _, ppid := range parents {
		zs := byParent[ppid]
		sort.Slice(zs, func(i, j int) bool { return zs[i].pid < zs[j].pid })
		comm, _ := env.Files.ReadFile(fmt.Sprintf("/proc/%d/comm", ppid))
		pcomm := strings.TrimSpace(string(comm))
		pstate, age := "", ""
		if b, err := env.Files.ReadFile(fmt.Sprintf("/proc/%d/stat", ppid)); err == nil {
			pstate, _, _ = procState(string(b))
			if ps, err := parseProcStat(string(b)); err == nil && up > 0 {
				age = humanDuration(up - float64(ps.startTicks)/clkTck)
			}
		}
		names := map[string]int{}
		var lines []string
		for i, z := range zs {
			names[z.comm]++
			if i < 10 {
				lines = append(lines, fmt.Sprintf("pid %-7d ppid %-7d Z  %s <defunct>", z.pid, ppid, z.comm))
			}
		}
		if len(zs) > 10 {
			lines = append(lines, fmt.Sprintf("... and %d more", len(zs)-10))
		}
		var kinds []string
		for n, c := range names {
			kinds = append(kinds, fmt.Sprintf("%s x%d", n, c))
		}
		sort.Strings(kinds)
		parent := procInfo(env, ppid)
		lines = append(lines, "parent: "+parent+"  state "+orDash(pstate)+", running for "+orDash(age))
		fields := map[string]any{
			"zombies": len(zs), "total_zombies": total, "pid_max": pidMax,
			"pid_pct":    ceilPct(uint64(total), uint64(pidMax)),
			"parent_pid": ppid, "parent": parent, "parent_comm": pcomm, "parent_state": pstate,
			"parent_age": age, "zombie_names": strings.Join(firstN(kinds, 5), ", "),
			"parent_stopped":     pstate == "T" || pstate == "t",
			"parent_is_pid1":     ppid == 1,
			"pid1_reaps_orphans": ppid != 1 || zombieInits[pcomm],
		}
		f.add(fields, Evidence{Source: "/proc/*/stat  [like ps -eo pid,ppid,stat,comm | awk '$3 ~ /Z/']", Excerpt: strings.Join(lines, "\n")})
	}
	return f
}
