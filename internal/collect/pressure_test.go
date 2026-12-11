package collect

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParsePSI(t *testing.T) {
	some, full, ok := parsePSI([]byte("some avg10=12.50 avg60=3.10 avg300=0.80 total=532592\nfull avg10=9.00 avg60=2.00 avg300=0.50 total=400000\n"))
	if !ok || some.avg10 != 12.5 || some.avg60 != 3.1 || some.total != 532592 || full.total != 400000 {
		t.Errorf("some %+v full %+v ok %v", some, full, ok)
	}
	if _, _, ok := parsePSI([]byte("")); ok {
		t.Error("empty pressure file parsed as PSI")
	}
}

func procStatLine(pid int, comm string, majflt int) string {
	// pid (comm) state ppid pgrp session tty tpgid flags minflt cminflt majflt cmajflt utime stime ... starttime(22) vsize rss(24)
	return strings.Join([]string{itoa(pid), "(" + comm + ")", "S", "1", "1", "1", "0", "-1", "0", "100", "0", itoa(majflt), "0", "5", "5",
		"0", "0", "20", "0", "1", "0", "1000", "100000", "2560"}, " ")
}

// pressureEnv returns an env whose Sleep turns the "before" files into
// the "after" ones: the two readings of the sample window.
func pressureEnv(t *testing.T, before, after map[string]string) *Env {
	env := testEnv(t, before, fakeRunner{})
	env.CPUSample = 2 * time.Second
	now := time.Date(2026, 12, 11, 20, 0, 0, 0, time.UTC)
	env.Now = func() time.Time { return now }
	env.Sleep = func(_ context.Context, d time.Duration) error {
		now = now.Add(d)
		for p, body := range after {
			full := filepath.Join(env.Files.Root, p)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}
	return env
}

func psi(someTotal, fullTotal int) string {
	return "some avg10=30.00 avg60=12.00 avg300=4.00 total=" + itoa(someTotal) + "\nfull avg10=20.00 avg60=8.00 avg300=2.00 total=" + itoa(fullTotal) + "\n"
}

func memStat(refaults, majfaults int) string {
	return "anon 1000\nfile 2000\nworkingset_refault_anon 0\nworkingset_refault_file " + itoa(refaults) + "\npgmajfault " + itoa(majfaults) + "\n"
}

// TestMemoryPressureNamesTheThrashingService: mysql.service thrashes at
// its 1G limit. Its parent (system.slice) and the machine see the same
// pressure; only the deepest scope, which names the culprit, is reported,
// with the process that takes the most major faults in it.
func TestMemoryPressureNamesTheThrashingService(t *testing.T) {
	const svc = "/sys/fs/cgroup/system.slice/mysql.service"
	before := map[string]string{
		"/proc/self/cgroup":                                         "0::/user.slice/user-0.slice/session-1.scope\n",
		"/proc/pressure/memory":                                     psi(1_000_000, 800_000),
		"/proc/vmstat":                                              "pgmajfault 50000\nworkingset_refault_anon 10\nworkingset_refault_file 90000\n",
		"/sys/fs/cgroup/cgroup.controllers":                         "cpu memory",
		"/sys/fs/cgroup/memory.pressure":                            psi(1_000_000, 800_000),
		"/sys/fs/cgroup/memory.stat":                                memStat(90010, 50000),
		"/sys/fs/cgroup/system.slice/memory.pressure":               psi(900_000, 700_000),
		"/sys/fs/cgroup/system.slice/memory.stat":                   memStat(80000, 40000),
		svc + "/memory.pressure":                                    psi(900_000, 700_000),
		svc + "/memory.stat":                                        memStat(80000, 40000),
		svc + "/memory.max":                                         "1073741824\n",
		svc + "/memory.current":                                     "1063256064\n",
		"/proc/meminfo":                                             "MemTotal: 8000000 kB\nMemAvailable: 3000000 kB\n",
		"/sys/fs/cgroup/system.slice/nginx.service/memory.pressure": psi(0, 0),
		"/sys/fs/cgroup/system.slice/nginx.service/memory.stat":     memStat(5, 5),
		"/proc/100/stat":                                            procStatLine(100, "mysqld", 30000),
		"/proc/100/cgroup":                                          "0::/system.slice/mysql.service\n",
		"/proc/200/stat":                                            procStatLine(200, "nginx", 10),
		"/proc/200/cgroup":                                          "0::/system.slice/nginx.service\n",
	}
	after := map[string]string{
		"/proc/pressure/memory": psi(1_800_000, 1_400_000), // +0.8s of 2s: 40%
		"/proc/vmstat":          "pgmajfault 60000\nworkingset_refault_anon 10\nworkingset_refault_file 110000\n",
		"/sys/fs/cgroup/system.slice/memory.pressure": psi(1_680_000, 1_200_000),
		"/sys/fs/cgroup/system.slice/memory.stat":     memStat(99000, 49800),
		svc + "/memory.pressure":                      psi(1_680_000, 1_200_000), // 39%
		svc + "/memory.stat":                          memStat(99000, 49800),     // 9500 refaults/s, 4900 majfaults/s
		"/proc/100/stat":                              procStatLine(100, "mysqld", 39700),
		"/proc/200/stat":                              procStatLine(200, "nginx", 12),
	}
	f := collectMemoryPressure(context.Background(), pressureEnv(t, before, after))
	if f.Status != StatusOK || len(f.Records) != 1 {
		t.Fatalf("want only mysql.service, got %s %q: %+v", f.Status, f.Note, f.Records)
	}
	r := f.Records[0].Fields
	if r["cgroup"] != "/system.slice/mysql.service" || r["unit"] != "mysql.service" || r["memory_limit"] != "1.0G" ||
		r["scope"] != "cgroup /system.slice/mysql.service (memory limit 1.0G)" {
		t.Errorf("scope: %v", r)
	}
	if r["refaults_per_s"] != 9500 || r["majfaults_per_s"] != 4900 || r["stall_pct"] != 39.0 || r["psi"] != true {
		t.Errorf("rates: %v", r)
	}
	// 1014M of 1024M used: 99.0%, rounded up, leaves 0%; the machine has 37%.
	if r["headroom_pct"] != 0 {
		t.Errorf("headroom: %v", r["headroom_pct"])
	}
	if r["top_process"] != "mysqld" || r["top_pid"] != 100 || r["top_majfaults_per_s"] != 4850 {
		t.Errorf("top process: %v", r)
	}
	ev := f.Records[0].Evidence
	if len(ev) != 2 || !strings.Contains(ev[0].Excerpt, "80000 -> 99000, 9500/s") || !strings.Contains(ev[1].Excerpt, "mysqld") || strings.Contains(ev[1].Excerpt, "nginx") {
		t.Errorf("evidence: %+v", ev)
	}
}

// TestMemoryPressureHistoryIsNotPressure: big counters since boot (an old
// one-off read) that do not move in the window are no pressure. In a
// container with its own cgroup namespace, the cgroup root is the
// container, a scope of its own; with nothing going on it has no record.
// Without PSI the report says stalls were not measured.
func TestMemoryPressureHistoryIsNotPressure(t *testing.T) {
	files := map[string]string{
		"/proc/self/cgroup":                 "0::/\n",
		"/proc/vmstat":                      "pgmajfault 900000\nworkingset_refault_file 2700000\n",
		"/sys/fs/cgroup/cgroup.controllers": "memory",
		"/sys/fs/cgroup/memory.pressure":    psi(5_000_000, 4_000_000),
		"/sys/fs/cgroup/memory.stat":        memStat(27404, 10),
		"/proc/7/stat":                      procStatLine(7, "app-worker", 3),
	}
	env := pressureEnv(t, files, nil)
	env.Vis = NewVisibility()
	f := collectMemoryPressure(context.Background(), env)
	if len(f.Records) != 1 {
		t.Fatalf("records: %+v", f.Records)
	}
	r := f.Records[0].Fields
	if r["scope"] != "the whole machine" || r["refaults_per_s"] != 0 || r["majfaults_per_s"] != 0 || r["psi"] != false || r["top_process"] != "" {
		t.Errorf("record: %v", r)
	}
	if _, limits := env.Vis.Snapshot(); !strings.Contains(strings.Join(limits, "\n"), "PSI") {
		t.Errorf("missing PSI not reported: %v", limits)
	}
}

// TestMemoryPressureOwnContainer: onduty in a thrashing container sees its
// cgroup root as "this container".
func TestMemoryPressureOwnContainer(t *testing.T) {
	before := map[string]string{
		"/proc/self/cgroup":                 "0::/\n",
		"/proc/pressure/memory":             psi(100, 100),
		"/proc/vmstat":                      "pgmajfault 10\nworkingset_refault_file 10\n",
		"/sys/fs/cgroup/cgroup.controllers": "memory",
		"/sys/fs/cgroup/memory.pressure":    psi(100, 100),
		"/sys/fs/cgroup/memory.stat":        memStat(100000, 100000),
		"/sys/fs/cgroup/memory.max":         "67108864\n",
		"/proc/29/stat":                     procStatLine(29, "search-indexer", 100000),
		"/proc/29/cgroup":                   "0::/\n",
	}
	after := map[string]string{
		"/proc/pressure/memory":          psi(20_000, 20_000),
		"/sys/fs/cgroup/memory.pressure": psi(20_000, 20_000),
		"/sys/fs/cgroup/memory.stat":     memStat(112560, 112562),
		"/proc/29/stat":                  procStatLine(29, "search-indexer", 112550),
	}
	f := collectMemoryPressure(context.Background(), pressureEnv(t, before, after))
	if len(f.Records) == 0 {
		t.Fatal("no records")
	}
	r := f.Records[0].Fields
	if r["scope"] != "this container (memory limit 64M)" || r["refaults_per_s"] != 6280 || r["top_process"] != "search-indexer" {
		t.Errorf("record: %v", r)
	}
}
