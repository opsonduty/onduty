package collect

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileReaderRecordsPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read anything")
	}
	r := fixtureRoot(t, map[string]string{"/var/log/nginx/error.log": "[emerg] x"})
	r.Vis = NewVisibility()
	if err := os.Chmod(filepath.Join(r.Root, "var/log/nginx/error.log"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Tail("/var/log/nginx/error.log", 100); err == nil {
		t.Fatal("expected permission error")
	}
	_, _ = r.ReadFile("/var/log/missing.log") // not-exist is not a blind spot
	paths, _ := r.Vis.Snapshot()
	if len(paths) != 1 || paths[0] != "/var/log/nginx/error.log" {
		t.Fatalf("recorded %v", paths)
	}
}

func TestServiceDownWithUnreadableLogSaysSo(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read anything")
	}
	env := testEnv(t, map[string]string{"/usr/sbin/nginx": "ELF", "/proc/1/comm": "sh\n", "/var/log/nginx/error.log": "[emerg] x"}, fakeRunner{})
	if err := os.Chmod(filepath.Join(env.Files.Root, "var/log/nginx/error.log"), 0); err != nil {
		t.Fatal(err)
	}
	f := collectServices(context.Background(), env)
	r := f.Records[0]
	denied := false
	for _, e := range r.Evidence {
		denied = denied || (e.Source == "/var/log/nginx/error.log" && strings.Contains(e.Excerpt, "permission denied"))
	}
	if r.Fields["unreadable_logs"] != "/var/log/nginx/error.log" || !denied {
		t.Fatalf("record: %+v", r)
	}
}

func TestPartialJournalIsALimitNotAnAnswer(t *testing.T) {
	env := testEnv(t, nil, fakeRunner{
		// journalctl exits 0 but only saw this user's messages.
		"journalctl -k -b --no-pager -o short-iso -n 5000": {Stdout: "-- No entries --\n",
			Stderr: "Hint: You are currently not seeing messages from other users and the system.\n"},
		"dmesg -T": {ExitCode: 1, Stderr: "dmesg: read kernel buffer failed: Operation not permitted\n"},
	})
	env.Vis = NewVisibility()
	collectOOMKills(context.Background(), env)
	_, limits := env.Vis.Snapshot()
	joined := strings.Join(limits, "\n")
	if !strings.Contains(joined, "journal: only this user's messages") || !strings.Contains(joined, "dmesg is not permitted") {
		t.Fatalf("limits: %v", limits)
	}
}

func TestNilVisibilityIsSafe(t *testing.T) {
	var v *Visibility
	v.limit("x")
	v.deniedIfPermission("/x", os.ErrPermission)
	if p, l := v.Snapshot(); p != nil || l != nil {
		t.Fatal("nil recorder should record nothing")
	}
}

// TestProcDenialsAreOneLine: as non-root, reading every process's
// /proc/<pid>/fd fails for other users' processes. Hundreds of entries
// would bury the paths that matter; they become one counted line.
func TestProcDenialsAreOneLine(t *testing.T) {
	v := NewVisibility()
	for i := 1; i <= 500; i++ {
		v.deniedIfPermission(fmt.Sprintf("/proc/%d/fd", i), fs.ErrPermission)
	}
	v.deniedIfPermission("/proc/7/fdinfo", fs.ErrPermission)
	v.deniedIfPermission("/var/log/nginx/error.log", fs.ErrPermission)
	paths, limits := v.Snapshot()
	if len(paths) != 1 || paths[0] != "/var/log/nginx/error.log" {
		t.Errorf("paths: %v", paths)
	}
	if len(limits) != 1 || !strings.Contains(limits[0], "500 process(es)") {
		t.Errorf("limits: %v", limits)
	}
}
