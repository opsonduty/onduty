package collect

import (
	"context"
	"fmt"
	"strconv"
	"strings"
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

func collectFilesystems(_ context.Context, env *Env) *Fact {
	f := newFact("filesystems")
	b, err := env.Files.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return f.fail(err)
	}
	seen := map[string]bool{}
	for _, m := range parseMountinfo(b) {
		if pseudoFS[m.fstype] || m.readOnly || seen[m.dev] {
			continue
		}
		st, err := env.Statfs(m.mountpoint)
		env.vis().deniedIfPermission(m.mountpoint, err)
		if err != nil || st.Blocks == 0 {
			continue
		}
		seen[m.dev] = true
		used := (st.Blocks - st.Bfree) * st.Bsize
		avail := st.Bavail * st.Bsize
		size := st.Blocks * st.Bsize
		usePct := ceilPct(used, used+avail)
		inodesUsed := st.Files - st.Ffree
		inodePct := ceilPct(inodesUsed, st.Files)
		f.add(map[string]any{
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
		}, Evidence{
			Source: fmt.Sprintf("statfs(%s)  [same numbers as df -h / df -i]", m.mountpoint),
			Excerpt: fmt.Sprintf("Filesystem  Type  Size  Used  Avail  Use%%  IUse%%  Mounted on\n%s  %s  %s  %s  %s  %d%%  %d%%  %s",
				m.source, m.fstype, humanBytes(size), humanBytes(used), humanBytes(avail), usePct, inodePct, m.mountpoint),
		})
	}
	return f
}
