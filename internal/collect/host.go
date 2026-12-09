package collect

import (
	"context"
	"runtime"
	"strconv"
	"strings"
)

func collectHost(_ context.Context, env *Env) *Fact {
	f := newFact("host")
	read := func(p string) string {
		b, _ := env.Files.ReadFile(p)
		return strings.TrimSpace(string(b))
	}
	osName := "unknown"
	for _, l := range strings.Split(read("/etc/os-release"), "\n") {
		if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
			osName = strings.Trim(v, `"`)
		}
	}
	up, _ := strconv.ParseFloat(strings.Fields(read("/proc/uptime") + " 0")[0], 64)
	f.add(map[string]any{
		"hostname": read("/proc/sys/kernel/hostname"),
		"kernel":   read("/proc/sys/kernel/osrelease"),
		"os":       osName,
		"uptime_s": int64(up),
		"uptime_h": humanDuration(up),
		"ncpu":     runtime.NumCPU(),
	})
	return f
}
