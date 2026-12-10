package collect

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFilesystemsGrowthNamesRecentFile(t *testing.T) {
	env := testEnv(t, map[string]string{
		"/proc/self/mountinfo":    "30 22 0:26 / /data rw - tmpfs tmpfs rw\n",
		"/data/archive.tar":       string(make([]byte, 4096)),
		"/data/logs/debug.log":    string(make([]byte, 1024)),
		"/data/logs/rotated.1.gz": "old",
	}, nil)
	old := time.Now().Add(-48 * time.Hour)
	for _, p := range []string{"/data/archive.tar", "/data/logs/rotated.1.gz"} {
		if err := os.Chtimes(filepath.Join(env.Files.Root, p), old, old); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	env.Statfs = func(string) (FSStat, error) {
		calls++
		free := uint64(200000) // 4 KiB blocks
		if calls > 1 {
			free -= 2560 // 10 MiB more used
		}
		return FSStat{Blocks: 262144, Bfree: free, Bavail: free, Bsize: 4096, Files: 100, Ffree: 90}, nil
	}
	base := time.Now()
	ticks := 0
	env.Now = func() time.Time { ticks++; return base.Add(time.Duration(ticks-1) * 5 * time.Second) }
	env.DiskSample = time.Millisecond

	f := collectFilesystems(context.Background(), env)
	if len(f.Records) != 1 {
		t.Fatalf("got %d records", len(f.Records))
	}
	r := f.Records[0].Fields
	if r["growing"] != true || r["grow_rate_h"] != "2.0M/s" {
		t.Fatalf("growth: %v", r)
	}
	// 200000-2560 blocks free = ~771 MiB at 2 MiB/s
	if eta := r["fill_eta_s"].(int64); eta < 380 || eta > 390 {
		t.Errorf("fill_eta_s = %d", eta)
	}
	if r["top_file"] != "/data/logs/debug.log" {
		t.Errorf("top_file = %v (the bigger archive is old and must not win)", r["top_file"])
	}
}

func TestFilesystemsNoGrowth(t *testing.T) {
	env := testEnv(t, map[string]string{"/proc/self/mountinfo": "30 22 0:26 / /data rw - tmpfs tmpfs rw\n"}, nil)
	env.Statfs = func(string) (FSStat, error) {
		return FSStat{Blocks: 1000, Bfree: 500, Bavail: 500, Bsize: 4096, Files: 100, Ffree: 90}, nil
	}
	env.DiskSample = time.Millisecond
	f := collectFilesystems(context.Background(), env)
	if r := f.Records[0].Fields; r["growing"] != false || r["top_file"] != nil {
		t.Errorf("static disk: %v", r)
	}
}
