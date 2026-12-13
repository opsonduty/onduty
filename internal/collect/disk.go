package collect

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Filesystem types that never fill up in a way an operator cares about
// (squashfs snaps are always 100% by design).
var pseudoFS = map[string]bool{
	"proc": true, "sysfs": true, "cgroup": true, "cgroup2": true, "devpts": true,
	"mqueue": true, "debugfs": true, "tracefs": true, "securityfs": true, "pstore": true,
	"bpf": true, "configfs": true, "fusectl": true, "hugetlbfs": true, "autofs": true,
	"binfmt_misc": true, "nsfs": true, "squashfs": true, "iso9660": true, "efivarfs": true,
	"devtmpfs": true, "ramfs": true, "rpc_pipefs": true, "fuse.lxcfs": true, "fuse.snapfuse": true,
}

type mount struct {
	dev, mountpoint, fstype, source string
	readOnly                        bool
}

// parseMountinfo parses /proc/self/mountinfo (see proc(5)).
func parseMountinfo(b []byte) []mount {
	var out []mount
	for _, l := range strings.Split(string(b), "\n") {
		left, right, ok := strings.Cut(l, " - ")
		if !ok {
			continue
		}
		lf, rf := strings.Fields(left), strings.Fields(right)
		if len(lf) < 6 || len(rf) < 2 {
			continue
		}
		ro := false
		for _, o := range strings.Split(lf[5], ",") {
			ro = ro || o == "ro"
		}
		out = append(out, mount{dev: lf[2], mountpoint: unescapeOctal(lf[4]), fstype: rf[0], source: rf[1], readOnly: ro})
	}
	return out
}

// unescapeOctal decodes \040-style escapes used in mountinfo.
func unescapeOctal(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// A filesystem counts as filling only on sustained growth: three samples
// (DiskSample apart in total), growth in each interval of at least
// growStep, and growMin overall (a rate of about 200 KiB/s over 5s), so a
// few log lines never count. A single burst (apt upgrade, a backup chunk,
// a build) grows in one interval, not both. Time to full is taken from the
// slower interval.
const (
	growMin     = 1 << 20
	growStep    = 256 << 10
	diskSamples = 3
)

type fsSample struct {
	m  mount
	st FSStat
}

type growth struct {
	grew        uint64
	rate        float64 // bytes/s, the slowest interval's
	used, steps []string
}

// sustainedGrowth reports whether dev grew by at least growStep in every
// interval between samples and growMin overall.
func sustainedGrowth(dev string, samples []map[string]fsSample, at []time.Time) (growth, bool) {
	var g growth
	if len(samples) < 2 {
		return g, false
	}
	usedAt := func(i int) (uint64, bool) {
		sm, ok := samples[i][dev]
		return (sm.st.Blocks - sm.st.Bfree) * sm.st.Bsize, ok
	}
	first, ok := usedAt(0)
	if !ok {
		return g, false
	}
	g.used = []string{humanBytes(first)}
	prev := first
	for i := 1; i < len(samples); i++ {
		u, ok := usedAt(i)
		secs := at[i].Sub(at[i-1]).Seconds()
		if !ok || secs <= 0 || u < prev+growStep {
			return g, false
		}
		if r := float64(u-prev) / secs; g.rate == 0 || r < g.rate {
			g.rate = r
		}
		g.used = append(g.used, humanBytes(u))
		g.steps = append(g.steps, fmt.Sprintf("+%s in %.1fs", humanBytes(u-prev), secs))
		prev = u
	}
	g.grew = prev - first
	return g, g.grew >= growMin
}

// errStatfsHung: statfs did not return within env.StatfsTimeout.
var errStatfsHung = errors.New("statfs did not return")

// statfsBounded calls env.Statfs, giving up after env.StatfsTimeout. The
// blocked call cannot be cancelled; its goroutine ends with the process.
func statfsBounded(env *Env, path string) (FSStat, error) {
	if env.StatfsTimeout <= 0 {
		return env.Statfs(path)
	}
	type res struct {
		st  FSStat
		err error
	}
	ch := make(chan res, 1)
	go func() { st, err := env.Statfs(path); ch <- res{st, err} }()
	t := time.NewTimer(env.StatfsTimeout)
	defer t.Stop()
	select {
	case r := <-ch:
		return r.st, r.err
	case <-t.C:
		return FSStat{}, errStatfsHung
	}
}

// sampleFilesystems statfs's every real mount once. Mounts in hung (by
// mountpoint) are skipped; a mount that does not answer is added to it.
func sampleFilesystems(env *Env, mounts []mount, hung map[string]string) map[string]fsSample {
	out := map[string]fsSample{}
	for _, m := range mounts {
		if pseudoFS[m.fstype] || m.readOnly || hung[m.mountpoint] != "" {
			continue
		}
		if _, dup := out[m.dev]; dup {
			continue
		}
		st, err := statfsBounded(env, m.mountpoint)
		if errors.Is(err, errStatfsHung) {
			hung[m.mountpoint] = m.fstype + " " + m.source
			continue
		}
		env.vis().deniedIfPermission(m.mountpoint, err)
		if err != nil || st.Blocks == 0 {
			continue
		}
		out[m.dev] = fsSample{m, st}
	}
	return out
}

func collectFilesystems(ctx context.Context, env *Env) *Fact {
	f := newFact("filesystems")
	b, err := env.Files.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return f.fail(err)
	}
	mounts := parseMountinfo(b)
	t0 := env.Now()
	hung := map[string]string{}
	defer func() {
		for mp, what := range hung {
			env.vis().limit(fmt.Sprintf("filesystems: %s (%s) did not answer statfs within %s: a hung network mount? Not checked", mp, what, env.StatfsTimeout))
		}
	}()
	samples := []map[string]fsSample{sampleFilesystems(env, mounts, hung)}
	at := []time.Time{t0}
	if env.DiskSample > 0 {
		for i := 1; i < diskSamples; i++ {
			if err := env.Sleep(ctx, env.DiskSample/(diskSamples-1)); err != nil {
				return f.fail(err)
			}
			samples = append(samples, sampleFilesystems(env, mounts, hung))
			at = append(at, env.Now())
		}
	}
	second := samples[len(samples)-1]
	elapsed := at[len(at)-1].Sub(t0).Seconds()

	seen := map[string]bool{}
	for _, m := range mounts { // mountinfo order, for a stable report
		cur, ok := second[m.dev]
		if !ok || seen[m.dev] || cur.m.mountpoint != m.mountpoint {
			continue
		}
		seen[m.dev] = true
		st := cur.st
		used := (st.Blocks - st.Bfree) * st.Bsize
		avail := st.Bavail * st.Bsize
		size := st.Blocks * st.Bsize
		usePct := ceilPct(used, used+avail)
		inodesUsed := st.Files - st.Ffree
		inodePct := ceilPct(inodesUsed, st.Files)
		fields := map[string]any{
			"mount":        m.mountpoint,
			"fstype":       m.fstype,
			"source":       m.source,
			"size_bytes":   size,
			"used_bytes":   used,
			"avail_bytes":  avail,
			"use_pct":      usePct,
			"size_h":       humanBytes(size),
			"used_h":       humanBytes(used),
			"avail_h":      humanBytes(avail),
			"inodes_total": st.Files,
			"inodes_used":  inodesUsed,
			"inode_pct":    inodePct,
			"growing":      false,
		}
		ev := []Evidence{{
			Source: fmt.Sprintf("statfs(%s)  [same numbers as df -h / df -i]", m.mountpoint),
			Excerpt: fmt.Sprintf("Filesystem  Type  Size  Used  Avail  Use%%  IUse%%  Mounted on\n%s  %s  %s  %s  %s  %d%%  %d%%  %s",
				m.source, m.fstype, humanBytes(size), humanBytes(used), humanBytes(avail), usePct, inodePct, m.mountpoint),
		}}
		var since time.Time
		if g, ok := sustainedGrowth(m.dev, samples, at); ok {
			eta := float64(avail) / g.rate
			fields["growing"] = true
			fields["grew_bytes"] = g.grew
			fields["grow_rate_h"] = humanBytes(uint64(g.rate)) + "/s"
			fields["fill_eta_s"] = int64(eta)
			fields["fill_eta_h"] = humanDuration(eta)
			fields["sample_s"] = round1(elapsed)
			ev = append(ev, Evidence{
				Source: fmt.Sprintf("statfs(%s) sampled %d times over %.1fs", m.mountpoint, len(samples), elapsed),
				Excerpt: fmt.Sprintf("used %s, grew in every interval (%s); %s free: full in about %s at the slower rate, %s/s",
					strings.Join(g.used, " -> "), strings.Join(g.steps, ", "), humanBytes(avail), humanDuration(eta), humanBytes(uint64(g.rate))),
			})
			since = t0.Add(-time.Second)
		}
		if since.IsZero() && usePct >= 95 {
			since = t0.Add(-time.Hour)
		}
		// Out of inodes: the culprit is many small files, not a big one.
		if inodePct >= 95 {
			if cd, cev := crowdedDir(ctx, env, m.mountpoint); cd != nil {
				fields["crowded_dir"] = cd.path
				fields["crowded_dir_entries"] = cd.n
				ev = append(ev, *cev)
			}
		}
		if !since.IsZero() {
			if rf, rev := recentFile(ctx, env, m.mountpoint, since); rf != nil {
				fields["top_file"] = rf.path
				fields["top_file_size_h"] = humanBytes(uint64(rf.size))
				fields["top_file_writer"] = rf.writer
				fields["writer_housekeeping"] = housekeepingPID(env, rf.writerPID) ||
					(rf.writerPID == 0 && hasPrefix(rf.path, pkgCacheDirs) && housekeepingRunning(env))
				ev = append(ev, *rev)
			}
		}
		if _, ok := fields["writer_housekeeping"]; !ok {
			fields["writer_housekeeping"] = false
		}
		f.add(fields, ev...)
	}
	inheritHousekeeping(f)
	return f
}

// inheritHousekeeping: in a container, / (overlay) and Docker's bind mounts
// (/etc/hostname, /etc/hosts) are one host filesystem seen twice. The
// growing file is found only under /, so a bind mount that grows with no
// file of its own takes /'s housekeeping verdict when statfs shows the same
// filesystem: the same size, and free space that differs by no more than
// what was measured growing.
func inheritHousekeeping(f *Fact) {
	for i := range f.Records {
		r := f.Records[i].Fields
		if r["growing"] != true || r["top_file"] != nil || r["writer_housekeeping"] == true {
			continue
		}
		for j := range f.Records {
			o := f.Records[j].Fields
			if i == j || o["writer_housekeeping"] != true || o["size_bytes"] != r["size_bytes"] {
				continue
			}
			a, _ := r["avail_bytes"].(uint64)
			b, _ := o["avail_bytes"].(uint64)
			g1, _ := r["grew_bytes"].(uint64)
			g2, _ := o["grew_bytes"].(uint64)
			if diff := max(a, b) - min(a, b); diff <= max(g1, g2) {
				r["writer_housekeeping"] = true
				r["same_fs_as"] = o["mount"]
				break
			}
		}
	}
}

// pkgCacheDirs hold the package managers' downloaded metadata and packages.
// A file there that nobody holds open any more, while a metadata refresh
// is still running, was written by that refresh: it closes each file as
// soon as it is downloaded.
var pkgCacheDirs = []string{"/var/cache/dnf", "/var/cache/yum", "/var/cache/apt", "/var/lib/apt/lists"}

type recent struct {
	path      string
	size      int64
	mtime     time.Time
	writer    string
	writerPID int // 0: no process has it open
}

type crowded struct {
	path string
	n    int // entries directly in it
}

// crowdedDir names the directory with the most entries directly in it on
// mountpoint's filesystem (a session store, cache or mail queue that ran
// the filesystem out of inodes), by a bounded metadata walk like
// du --inodes. Nothing is opened or read.
func crowdedDir(ctx context.Context, env *Env, mountpoint string) (*crowded, *Evidence) {
	deadline := time.Now().Add(3 * time.Second)
	count := map[string]int{}
	walked, partial := 0, false
	err := env.Files.WalkMetaAll(mountpoint, 200000, func() bool { return ctx.Err() != nil || time.Now().After(deadline) },
		func(p string, _ fs.FileInfo) {
			walked++
			count[path.Dir(p)]++
		})
	if errors.Is(err, ErrWalkBudget) {
		partial = true
	}
	type dc struct {
		dir string
		n   int
	}
	var ds []dc
	for d, n := range count {
		ds = append(ds, dc{d, n})
	}
	if len(ds) == 0 {
		return nil, nil
	}
	sort.Slice(ds, func(i, j int) bool {
		if ds[i].n != ds[j].n {
			return ds[i].n > ds[j].n
		}
		return ds[i].dir < ds[j].dir
	})
	var lines []string
	for _, d := range ds[:min(3, len(ds))] {
		lines = append(lines, fmt.Sprintf("%8d  %s", d.n, d.dir))
	}
	ex := fmt.Sprintf("entries directly in each directory (top %d of %d entries walked):\n%s", min(3, len(ds)), walked, strings.Join(lines, "\n"))
	if partial {
		ex += fmt.Sprintf("\n(walk stopped after %d entries: the filesystem is larger than onduty scans)", walked)
	}
	return &crowded{ds[0].dir, ds[0].n}, &Evidence{Source: fmt.Sprintf("metadata walk of %s  [like du --inodes -x]", mountpoint), Excerpt: ex}
}

// recentFile names the largest file on mountpoint's filesystem modified
// since `since`: first among files held open by processes (which also finds
// deleted-but-open files and names the writer, like lsof), then by a bounded
// metadata walk (like find -xdev -newermt). Nothing is opened or read.
func recentFile(ctx context.Context, env *Env, mountpoint string, since time.Time) (*recent, *Evidence) {
	root, err := env.Files.StatMeta(mountpoint)
	if err != nil {
		return nil, nil
	}
	dev, ok := devOf(root)
	if !ok {
		return nil, nil
	}
	var best *recent
	consider := func(c recent) {
		if c.mtime.Before(since) {
			return
		}
		if best == nil || c.size > best.size || (c.size == best.size && best.writer == "" && c.writer != "") {
			cc := c
			best = &cc
		}
	}

	// 1. Open files (cheap, names the writer).
	hidden := false
	writers := map[string]string{}
	writerPIDs := map[string]int{}
	for _, pid := range listPIDs(env) {
		if pid == env.SelfPID {
			continue
		}
		dir := fmt.Sprintf("/proc/%d/fd", pid)
		ents, err := env.Files.ReadDir(dir)
		if err != nil {
			hidden = true
			continue
		}
		for _, e := range ents {
			t, err := env.Files.Readlink(dir + "/" + e.Name())
			if err != nil || !strings.HasPrefix(t, "/") || hasPrefix(t, []string{"/dev", "/proc", "/sys"}) {
				continue
			}
			info, err := env.Files.StatFD(dir + "/" + e.Name())
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			if d, ok := devOf(info); !ok || d != dev {
				continue
			}
			w := pid2name(env, pid)
			if _, dup := writers[t]; !dup {
				writers[t], writerPIDs[t] = w, pid
			}
			consider(recent{path: t, size: info.Size(), mtime: info.ModTime(), writer: writers[t], writerPID: writerPIDs[t]})
		}
	}
	if hidden && os.Geteuid() != 0 {
		env.vis().limit("disk: files held open by other users' processes are not visible, so the process writing to a filling disk may not be named")
	}

	// 2. Metadata walk of the filesystem, bounded in entries and time.
	deadline := time.Now().Add(3 * time.Second)
	walked, partial := 0, false
	err = env.Files.WalkMeta(mountpoint, 200000, func() bool { return ctx.Err() != nil || time.Now().After(deadline) },
		func(p string, info fs.FileInfo) {
			walked++
			consider(recent{path: p, size: info.Size(), mtime: info.ModTime(), writer: writers[p], writerPID: writerPIDs[p]})
		})
	if errors.Is(err, ErrWalkBudget) {
		partial = true
	}
	if best == nil {
		return nil, nil
	}
	ex := fmt.Sprintf("largest file modified since %s: %s  %s  modified %s",
		since.Format("15:04:05"), humanBytes(uint64(best.size)), best.path, best.mtime.Format("15:04:05"))
	if best.writer != "" {
		ex += "\nheld open by " + best.writer
	}
	if partial {
		ex += fmt.Sprintf("\n(walk stopped after %d files: the filesystem is larger than onduty scans)", walked)
	}
	return best, &Evidence{Source: fmt.Sprintf("/proc/*/fd and a metadata walk of %s  [like lsof +D / find -xdev -newermt]", mountpoint), Excerpt: ex}
}
