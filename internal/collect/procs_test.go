package collect

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// statLine is a /proc/<pid>/stat line with utime = ticks.
func statLine(pid int, comm string, ticks uint64) string {
	// fields 3..24: state ppid pgrp session tty tpgid flags minflt cminflt
	// majflt cmajflt utime stime cutime cstime priority nice threads
	// itrealvalue starttime vsize rss
	return fmt.Sprintf("%d (%s) R 1 1 1 0 -1 0 0 0 0 0 %d 0 0 0 20 0 1 0 100 1000 10", pid, comm, ticks)
}

// TestRunawayTimedPerProcess: a scan of /proc takes time. A process pinned
// at 100% is measured over the time between its own two reads. Timing it
// by the whole scan (both scans plus the sleep) undercounted it, close to
// or below runaway-cpu's 80%.
func TestRunawayTimedPerProcess(t *testing.T) {
	files := map[string]string{"/proc/uptime": "1000.0 0\n", "/etc/passwd": "root:x:0:0::/root:/bin/sh\n"}
	// 40 idle processes, then the hog (pid 500), last in each scan.
	for pid := 100; pid < 140; pid++ {
		files[fmt.Sprintf("/proc/%d/stat", pid)] = statLine(pid, "idle", 5)
	}
	files["/proc/500/stat"] = statLine(500, "yes", 1000)
	files["/proc/500/cmdline"] = "yes\x00"
	files["/proc/500/status"] = "Uid:\t0\t0\t0\t0\n"
	env := testEnv(t, files, nil)
	env.CPUSample = 2 * time.Second

	// Each process read takes 25ms of fake time (a slow /proc on a busy
	// box), so the hog's own interval is 2s + 41 reads = 3.025s, while the
	// two scans and the sleep take about 4.1s. The hog runs flat out: 302
	// ticks (3.02s) of CPU, written while the collector sleeps.
	clock := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	env.Now = func() time.Time { clock = clock.Add(25 * time.Millisecond); return clock }
	env.Sleep = func(_ context.Context, d time.Duration) error {
		clock = clock.Add(d)
		return os.WriteFile(filepath.Join(env.Files.Root, "/proc/500/stat"), []byte(statLine(500, "yes", 1302)), 0o644)
	}
	f := collectProcesses(context.Background(), env)
	if len(f.Records) != 1 {
		t.Fatalf("records: %+v", f.Records)
	}
	r := f.Records[0]
	if r.Fields["comm"] != "yes" || r.Fields["cpu_pct"].(float64) < 99 {
		t.Errorf("a pinned process must measure ~100%%: %v", r.Fields)
	}
	if !strings.Contains(r.Evidence[0].Source, "sampled over 3.0s") {
		t.Errorf("evidence: %s", r.Evidence[0].Source)
	}
}

// TestLoadNamesBusiestCommands: high load from many modest processes
// (six yes at ~33% on two CPUs) is named by command, from the same sample
// the processes collector uses.
func TestLoadNamesBusiestCommands(t *testing.T) {
	files := map[string]string{
		"/proc/uptime": "1000.0 0\n", "/proc/loadavg": "4.38 1.43 0.58 7/238 1265006\n",
		"/proc/stat": "cpu  1 2 3\ncpu0 1 2 3\ncpu1 1 2 3\n",
	}
	// pids 200-205: yes, 66 ticks each over the 2s sample (~33%);
	// 300: java at 25 ticks (~12%); 301: sshd at 4 ticks (~2%, too small).
	for pid := 200; pid <= 205; pid++ {
		files[fmt.Sprintf("/proc/%d/stat", pid)] = statLine(pid, "yes", 0)
	}
	files["/proc/300/stat"] = statLine(300, "java", 0)
	files["/proc/301/stat"] = statLine(301, "sshd", 0)
	env := testEnv(t, files, nil)
	env.CPUSample = 2 * time.Second
	clock := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	env.Now = func() time.Time { return clock }
	env.Sleep = func(_ context.Context, d time.Duration) error {
		clock = clock.Add(d)
		for pid := 200; pid <= 205; pid++ {
			_ = os.WriteFile(filepath.Join(env.Files.Root, fmt.Sprintf("/proc/%d/stat", pid)), []byte(statLine(pid, "yes", 66)), 0o644)
		}
		_ = os.WriteFile(filepath.Join(env.Files.Root, "/proc/300/stat"), []byte(statLine(300, "java", 25)), 0o644)
		return os.WriteFile(filepath.Join(env.Files.Root, "/proc/301/stat"), []byte(statLine(301, "sshd", 4)), 0o644)
	}
	sleeps := 0
	inner := env.Sleep
	env.Sleep = func(ctx context.Context, d time.Duration) error { sleeps++; return inner(ctx, d) }

	procs := collectProcesses(context.Background(), env)
	load := collectLoad(context.Background(), env)
	if sleeps != 1 {
		t.Errorf("the CPU sample must be taken once and shared, slept %d times", sleeps)
	}
	if len(procs.Records) != 5 {
		t.Errorf("processes still lists the top 5: %d", len(procs.Records))
	}
	r := load.Records[0]
	if got, want := r.Fields["top_cpu"], "yes x6, ~198% CPU total; java (pid 300), ~12% CPU"; got != want {
		t.Errorf("top_cpu = %q, want %q", got, want)
	}
	if len(r.Evidence) != 2 || !strings.Contains(r.Evidence[1].Excerpt, "yes                6 process(es)   198.0% CPU") {
		t.Errorf("evidence: %+v", r.Evidence)
	}
}

// TestHousekeeping: the distros' own scheduled jobs are busy by design for a
// while (EL8's dnf-makecache.timer ran "dnf makecache --timer" at 98% CPU
// 8s after boot and was reported as runaway); anything else, or the same
// job stuck for longer, is not housekeeping.
func TestHousekeeping(t *testing.T) {
	cases := []struct {
		cmd  string
		age  float64
		want bool
	}{
		{"/usr/libexec/platform-python /usr/bin/dnf makecache --timer", 8, true},
		{"/usr/bin/python3 /usr/bin/dnf-3 makecache --timer", 60, true},
		{"/usr/bin/python /usr/bin/yum makecache fast", 120, true},
		{"/bin/sh /usr/lib/apt/apt.systemd.daily update", 30, true},
		{"/usr/bin/python3 /usr/bin/unattended-upgrade", 300, true},
		{"/usr/bin/mandb --quiet", 40, true},
		{"/usr/bin/updatedb.plocate", 90, true},
		{"/usr/sbin/logrotate /etc/logrotate.conf", 200, true},
		{"/usr/libexec/platform-python /usr/bin/dnf makecache --timer", 3600, false}, // stuck for an hour
		{"/bin/sh /usr/local/bin/report-worker", 8, false},
		{"/usr/bin/dnf -y upgrade", 30, false},
		{"/usr/local/bin/mandbx-exporter", 10, false},
		{"/usr/bin/python3 /srv/app/logrotate_helper.py", 10, false},
	}
	for _, c := range cases {
		if got := isHousekeeping(c.cmd, c.age); got != c.want {
			t.Errorf("isHousekeeping(%q, %v) = %v, want %v", c.cmd, c.age, got, c.want)
		}
	}
}

// TestHousekeepingPID: disk-filling asks whether the process writing the
// growing file is such a job (EL8's dnf makecache --timer downloads repo
// metadata at up to 17 MB/s right after boot).
func TestHousekeepingPID(t *testing.T) {
	env := testEnv(t, map[string]string{
		"/proc/uptime":     "10.0 0\n", // statLine starts every process at 1s: 9s old
		"/proc/36/stat":    statLine(36, "dnf", 500),
		"/proc/36/cmdline": "/usr/libexec/platform-python\x00/usr/bin/dnf\x00makecache\x00--timer\x00",
		"/proc/50/stat":    statLine(50, "pg_dump", 500),
		"/proc/50/cmdline": "pg_dump\x00-f\x00/backup/db.sql\x00",
		"/proc/60/cmdline": "/usr/bin/dnf\x00makecache\x00", // no stat: age unknown
	}, nil)
	for pid, want := range map[int]bool{36: true, 50: false, 60: false, 0: false, 99: false} {
		if got := housekeepingPID(env, pid); got != want {
			t.Errorf("housekeepingPID(%d) = %v, want %v", pid, got, want)
		}
	}
}

// TestHousekeepingRunning: dnf makecache closes each metadata file as soon
// as it is downloaded, so the growing file often has no writer; disk-filling
// then asks whether a refresh is running at all.
func TestHousekeepingRunning(t *testing.T) {
	files := map[string]string{
		"/proc/uptime":     "10.0 0\n",
		"/proc/50/stat":    statLine(50, "nginx", 5),
		"/proc/50/cmdline": "nginx: worker process\x00",
	}
	if housekeepingRunning(testEnv(t, files, nil)) {
		t.Error("only nginx runs: no housekeeping")
	}
	files["/proc/37/stat"] = statLine(37, "dnf", 500)
	files["/proc/37/cmdline"] = "/usr/libexec/platform-python\x00/usr/bin/dnf\x00makecache\x00--timer\x00"
	if !housekeepingRunning(testEnv(t, files, nil)) {
		t.Error("dnf makecache --timer runs: housekeeping")
	}
	if !hasPrefix("/var/cache/dnf/baseos-3e60/repodata/71f8-primary.xml.gz", pkgCacheDirs) || hasPrefix("/var/cache/dnfx/a", pkgCacheDirs) || hasPrefix("/var/log/app.log", pkgCacheDirs) {
		t.Error("pkgCacheDirs")
	}
}
