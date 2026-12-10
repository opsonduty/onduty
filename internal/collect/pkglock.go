package collect

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// pkgLocks are the lock files package managers take while they work.
// dpkg/apt and rpm use fcntl/flock locks (visible in /proc/locks); dnf and
// yum also write their pid into a pid file.
var pkgLocks = []struct{ path, tool string }{
	{"/var/lib/dpkg/lock-frontend", "apt/dpkg"},
	{"/var/lib/dpkg/lock", "dpkg"},
	{"/var/lib/apt/lists/lock", "apt"},
	{"/var/cache/apt/archives/lock", "apt"},
	{"/var/lib/rpm/.rpm.lock", "rpm"},
	{"/usr/lib/sysimage/rpm/.rpm.lock", "rpm"},
	{"/var/lib/dnf/rpmdb_lock.pid", "dnf"},
	{"/var/cache/dnf/metadata_lock.pid", "dnf"},
	{"/var/cache/dnf/download_lock.pid", "dnf"},
	{"/run/yum.pid", "yum"},
	{"/var/run/yum.pid", "yum"},
}

// What package managers print when the lock is taken.
var pkgLockLogRe = regexp.MustCompile(`(?i)could not get lock|unable to acquire the dpkg frontend lock|unable to lock the administration directory|waiting for cache lock|dpkg frontend lock.*held|another app is currently holding the yum lock|waiting for process with pid \d+ to finish|database is locked.*rpm|rpmdb.*lock`)

// lockHeldByRe: "It is held by process 1234 (apt-get)".
var lockHeldByRe = regexp.MustCompile(`held by process (\d+)(?: \(([^)]+)\))?`)

// dpkgInterruptedRe is apt's message after an interrupted dpkg run.
var dpkgInterruptedRe = regexp.MustCompile(`(?i)dpkg was interrupted`)

type procLock struct {
	pid    int
	ino    uint64
	kind   string // POSIX, FLOCK, OFDLCK
	waiter bool   // "->": blocked waiting for the lock
	line   string
}

// parseProcLocks parses /proc/locks, e.g.
//
//	1: POSIX  ADVISORY  WRITE 1234 08:01:131090 0 EOF
//	1: -> POSIX  ADVISORY  WRITE 1300 08:01:131090 0 EOF
func parseProcLocks(b []byte) []procLock {
	var out []procLock
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 6 {
			continue
		}
		pl := procLock{line: strings.TrimSpace(l)}
		i := 1
		if f[1] == "->" {
			pl.waiter = true
			i = 2
		}
		if len(f) < i+5 {
			continue
		}
		pl.kind = f[i]
		pid, err := strconv.Atoi(f[i+3])
		if err != nil {
			continue
		}
		pl.pid = pid
		parts := strings.Split(f[i+4], ":")
		if len(parts) != 3 {
			continue
		}
		pl.ino = atou(parts[2])
		out = append(out, pl)
	}
	return out
}

// procAge returns how long pid has been running, in seconds (-1: unknown),
// and its state letter.
func procAge(env *Env, pid int) (float64, string) {
	b, err := env.Files.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return -1, ""
	}
	st, _, _ := procState(string(b))
	ps, err := parseProcStat(string(b))
	up := uptime(env)
	if err != nil || up == 0 {
		return -1, st
	}
	return up - float64(ps.startTicks)/clkTck, st
}

func collectPkgLocks(_ context.Context, env *Env) *Fact {
	f := newFact("pkg_locks")
	locksB, lerr := env.Files.ReadFile("/proc/locks")
	locks := parseProcLocks(locksB)

	// Package-manager complaints in the logs, and which pid they blame.
	logs := dedupe(append(appLogs(env), append(logsIn(env, "/var/log/apt", regexp.MustCompile(`\.log$`)),
		logsIn(env, "/var/log/unattended-upgrades", regexp.MustCompile(`\.log$`))...)...))
	scan := scanLogs(env, logs, pkgLockLogRe, 256<<10)
	blamed := 0
	if m := lockHeldByRe.FindStringSubmatch(scan.last); m != nil {
		blamed, _ = strconv.Atoi(m[1])
	}
	interrupted := scanLogs(env, logs, dpkgInterruptedRe, 256<<10).count > 0
	if ents, err := env.Files.ReadDir("/var/lib/dpkg/updates"); err == nil && len(ents) > 0 {
		interrupted = true
	}

	seen := map[int]bool{}
	for _, lk := range pkgLocks {
		info, err := env.Files.StatMeta(lk.path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			continue
		}
		var holders, waiters []procLock
		for _, pl := range locks {
			if pl.ino != st.Ino {
				continue
			}
			if pl.waiter {
				waiters = append(waiters, pl)
			} else {
				holders = append(holders, pl)
			}
		}
		holderPID := 0
		var ev []Evidence
		lines := []string{}
		if len(holders) > 0 {
			holderPID = holders[0].pid
			for _, h := range holders {
				lines = append(lines, h.line)
			}
			for _, w := range waiters {
				lines = append(lines, w.line+"   (waiting)")
			}
			ev = append(ev, Evidence{Source: "/proc/locks  [like lsof " + lk.path + "]", Excerpt: fmt.Sprintf("%s is inode %d\n%s", lk.path, st.Ino, strings.Join(lines, "\n"))})
		} else if strings.HasSuffix(lk.path, ".pid") {
			// dnf/yum pid files: the lock is the live pid written in it.
			if b, err := env.Files.ReadFile(lk.path); err == nil {
				if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && env.Files.Exists(fmt.Sprintf("/proc/%d/stat", pid)) {
					holderPID = pid
					ev = append(ev, Evidence{Source: lk.path, Excerpt: strings.TrimSpace(string(b)) + "  (pid is alive)"})
				}
			}
		}
		if holderPID == 0 || seen[holderPID] {
			continue
		}
		seen[holderPID] = true
		age, state := procAge(env, holderPID)
		holder := procInfo(env, holderPID)
		ev = append(ev, Evidence{Source: fmt.Sprintf("/proc/%d/stat, /proc/%d/cmdline", holderPID, holderPID),
			Excerpt: fmt.Sprintf("%s\nstate %s, running for %s", holder, orDash(state), humanDuration(max(age, 0)))})
		ev = append(ev, scan.evidence...)
		f.add(map[string]any{
			"lock": lk.path, "tool": lk.tool, "holder": holder, "holder_pid": holderPID,
			"holder_age_s": int64(age), "holder_age": humanDuration(max(age, 0)), "holder_state": state,
			"holder_stopped": state == "T" || state == "t", "waiters": len(waiters),
			"log_hits": scan.count, "last_hit": scan.last, "blamed_pid": blamed,
			"dpkg_interrupted": interrupted,
		}, ev...)
	}
	if lerr != nil && len(f.Records) == 0 {
		return f.unavailable("/proc/locks not readable: %v", lerr)
	}
	sort.SliceStable(f.Records, func(i, j int) bool {
		return f.Records[i].Fields["holder_age_s"].(int64) > f.Records[j].Fields["holder_age_s"].(int64)
	})
	return f
}
