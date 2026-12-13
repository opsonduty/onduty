package collect

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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
		free := uint64(200000) - uint64(calls-1)*1280 // 5 MiB more used per sample (4 KiB blocks)
		return FSStat{Blocks: 262144, Bfree: free, Bavail: free, Bsize: 4096, Files: 100, Ffree: 90}, nil
	}
	base := time.Now()
	ticks := 0
	env.Now = func() time.Time { ticks++; return base.Add(time.Duration(ticks-1) * 2500 * time.Millisecond) }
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

// growthEnv returns an env whose /data reports usedMiB[i] at sample i,
// samples 2.5s apart, on a 1 GiB filesystem.
func growthEnv(t *testing.T, usedMiB ...uint64) *Env {
	env := testEnv(t, map[string]string{"/proc/self/mountinfo": "30 22 0:26 / /data rw - tmpfs tmpfs rw\n"}, nil)
	calls := 0
	env.Statfs = func(string) (FSStat, error) {
		u := usedMiB[min(calls, len(usedMiB)-1)] * 256 // 4 KiB blocks
		calls++
		return FSStat{Blocks: 262144, Bfree: 262144 - u, Bavail: 262144 - u, Bsize: 4096, Files: 100, Ffree: 90}, nil
	}
	base := time.Now()
	ticks := 0
	env.Now = func() time.Time { ticks++; return base.Add(time.Duration(ticks-1) * 2500 * time.Millisecond) }
	env.DiskSample = time.Millisecond
	return env
}

// TestFilesystemsBurstIsNotFilling: apt upgrade, a backup chunk or a build
// writes a burst. Growth in one interval only, or too little in one, is not
// a disk filling up; steady growth is.
func TestFilesystemsBurstIsNotFilling(t *testing.T) {
	for _, c := range []struct {
		name    string
		usedMiB []uint64
		growing bool
	}{
		{"one burst, then quiet", []uint64{100, 140, 140}, false},
		{"quiet, then a burst", []uint64{100, 100, 140}, false},
		{"burst, then cleaned up", []uint64{100, 140, 101}, false},
		{"steady but tiny (log lines)", []uint64{100, 100, 100}, false},
		{"steady 1 MiB/s", []uint64{100, 102, 105}, true},
	} {
		f := collectFilesystems(context.Background(), growthEnv(t, c.usedMiB...))
		r := f.Records[0].Fields
		if r["growing"] != c.growing {
			t.Errorf("%s: growing = %v, want %v (%v)", c.name, r["growing"], c.growing, r)
		}
		if c.growing && r["grow_rate_h"] != "819K/s" {
			t.Errorf("%s: the slower interval sets the rate: %v", c.name, r["grow_rate_h"])
		}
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

// TestHungNetworkMountDoesNotBlock: statfs on a hard-mounted NFS share
// whose server is gone never returns. onduty gives up on that mount, reports
// the others and says which mount did not answer.
func TestHungNetworkMountDoesNotBlock(t *testing.T) {
	env := testEnv(t, map[string]string{"/proc/self/mountinfo": "22 1 8:1 / / rw - ext4 /dev/sda1 rw\n40 22 0:50 / /mnt/backup rw - nfs4 nas:/export/backup rw\n"}, nil)
	env.Vis = NewVisibility()
	env.StatfsTimeout = 50 * time.Millisecond
	env.DiskSample = time.Millisecond
	block := make(chan struct{})
	defer close(block)
	var calls atomic.Int32
	env.Statfs = func(p string) (FSStat, error) {
		if p == "/mnt/backup" {
			calls.Add(1)
			<-block // a hung NFS server
		}
		return FSStat{Blocks: 1000, Bfree: 600, Bavail: 550, Bsize: 4096, Files: 100, Ffree: 90}, nil
	}
	start := time.Now()
	f := collectFilesystems(context.Background(), env)
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v", d)
	}
	if len(f.Records) != 1 || f.Records[0].Fields["mount"] != "/" {
		t.Fatalf("records: %+v", f.Records)
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("the hung mount was tried %d times; once is enough", n)
	}
	_, limits := env.Vis.Snapshot()
	if len(limits) != 1 || !strings.Contains(limits[0], "/mnt/backup (nfs4 nas:/export/backup) did not answer") {
		t.Errorf("limits: %v", limits)
	}
}

// TestRunAllDeadline: a collector blocked in a syscall that cannot be
// cancelled must not stop the report; the others' facts are kept.
func TestRunAllDeadline(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	env := &Env{CollectTimeout: 50 * time.Millisecond}
	cs := []Collector{
		{"quick", func(context.Context, *Env) *Fact { f := newFact("quick"); f.add(map[string]any{"ok": true}); return f }},
		{"stuck", func(context.Context, *Env) *Fact { <-block; return newFact("stuck") }},
	}
	start := time.Now()
	facts := RunAll(context.Background(), env, cs)
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %v", d)
	}
	if facts["quick"] == nil || len(facts["quick"].Records) != 1 {
		t.Errorf("quick fact lost: %+v", facts["quick"])
	}
	if s := facts["stuck"]; s == nil || s.Status != StatusError || !strings.Contains(s.Note, "timed out") {
		t.Errorf("stuck fact: %+v", s)
	}
}

// TestInodesExhaustedNamesCrowdedDir: a filesystem out of inodes but not
// space is named by the directory holding the most entries, not by the
// largest recent file (an empty file, which said nothing).
func TestInodesExhaustedNamesCrowdedDir(t *testing.T) {
	files := map[string]string{
		"/proc/self/mountinfo": "30 22 0:26 / /srv rw - ext4 /dev/sdb1 rw\n",
		"/srv/backup/db.tar":   string(make([]byte, 8192)),
		"/srv/app/cache/x/a":   "",
		"/srv/app/cache/x/b":   "",
		"/srv/app/config.yaml": "a: 1",
	}
	for i := 0; i < 40; i++ {
		files[filepath.Join("/srv/www/sessions", "sess_"+strings.Repeat("a", i+1))] = ""
	}
	env := testEnv(t, files, nil)
	env.Statfs = func(string) (FSStat, error) {
		// 30% of space used, 99% of inodes.
		return FSStat{Blocks: 1000, Bfree: 700, Bavail: 700, Bsize: 4096, Files: 1000, Ffree: 10}, nil
	}
	f := collectFilesystems(context.Background(), env)
	if len(f.Records) != 1 {
		t.Fatalf("records: %+v", f.Records)
	}
	r := f.Records[0]
	if r.Fields["crowded_dir"] != "/srv/www/sessions" || r.Fields["crowded_dir_entries"] != 40 {
		t.Errorf("crowded dir: %v", r.Fields)
	}
	if _, ok := r.Fields["top_file"]; ok {
		t.Errorf("an inode problem must not name the largest file: %v", r.Fields["top_file"])
	}
	ev := r.Evidence[len(r.Evidence)-1]
	if !strings.Contains(ev.Source, "du --inodes") || !strings.Contains(ev.Excerpt, "      40  /srv/www/sessions") {
		t.Errorf("evidence: %+v", ev)
	}
}

// TestInheritHousekeeping: on Rocky 8, dnf makecache grew / (overlay) and,
// seen through the same host filesystem, /etc/hostname. / named the dnf
// cache file and was let off; /etc/hostname, with no file of its own, was
// reported as filling. A mount with the same size and free space within
// the growth is the same filesystem and takes /'s verdict; another disk of
// the same size but different free space does not.
func TestInheritHousekeeping(t *testing.T) {
	const size, grew = uint64(28 << 30), uint64(110 << 20)
	rec := func(mount string, avail uint64, hk bool, top any) Record {
		return Record{Fields: map[string]any{"mount": mount, "growing": true, "size_bytes": size, "avail_bytes": avail,
			"grew_bytes": grew, "writer_housekeeping": hk, "top_file": top}}
	}
	f := &Fact{Records: []Record{
		rec("/", 9<<30, true, "/var/cache/dnf/x/primary.xml.gz"),
		rec("/etc/hostname", 9<<30-50<<20, false, nil), // sampled a moment later
		rec("/data", 2<<30, false, nil),                // another 28G disk, filling
	}}
	inheritHousekeeping(f)
	if f.Records[1].Fields["writer_housekeeping"] != true || f.Records[1].Fields["same_fs_as"] != "/" {
		t.Errorf("/etc/hostname: %v", f.Records[1].Fields)
	}
	if f.Records[2].Fields["writer_housekeeping"] != false {
		t.Errorf("/data is another disk: %v", f.Records[2].Fields)
	}
}
