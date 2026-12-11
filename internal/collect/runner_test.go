package collect

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckRejectsNonAllowListed(t *testing.T) {
	cases := [][]string{
		// destructive commands
		{"rm", "-rf", "/"},
		{"kill", "-9", "1"},
		{"reboot"},
		{"shutdown", "-h", "now"},
		{"dd", "if=/dev/zero", "of=/dev/sda"},
		{"mkfs.ext4", "/dev/sda1"},
		// shells and interpreters
		{"sh", "-c", "ls"},
		{"bash", "-c", "id"},
		{"python3", "-c", "print(1)"},
		// write verbs of allowed binaries
		{"systemctl", "restart", "nginx"},
		{"systemctl", "stop", "nginx.service"},
		{"systemctl", "start", "nginx.service"},
		{"systemctl", "disable", "nginx.service"},
		{"systemctl", "mask", "nginx.service"},
		{"systemctl", "daemon-reload"},
		{"journalctl", "--vacuum-size=1M"},
		{"journalctl", "--rotate"},
		{"journalctl", "--flush"},
		{"dmesg", "-C"},
		{"dmesg", "--clear"},
		{"dmesg", "-c"},
		// allowed command with an extra, missing or reordered argument
		{"dmesg", "-T", "-C"},
		{"systemctl", "list-units", "--type=service", "--state=failed", "--no-legend", "--plain"},
		{"systemctl", "list-units", "--type=service", "--state=failed", "--no-legend", "--plain", "--no-pager", "--now"},
		{"journalctl", "-b", "-k", "--no-pager", "-o", "short-iso", "-n", "10"},
		// placeholder abuse
		{"systemctl", "is-enabled", "--now"},
		{"systemctl", "is-enabled", "-H"},
		{"systemctl", "is-enabled", "nginx; rm -rf /"},
		{"systemctl", "is-enabled", "$(reboot)"},
		{"systemctl", "is-enabled", "../../etc/passwd"},
		{"systemctl", "is-enabled", "nginx service"},
		{"systemctl", "is-enabled", "nginx\nreboot"},
		{"systemctl", "is-enabled", ""},
		{"systemctl", "is-enabled", strings.Repeat("a", 200)},
		{"systemctl", "is-enabled", `nginx\.service`},        // only \xNN escapes
		{"systemctl", "is-enabled", `a\x2`},                  // truncated escape
		{"systemctl", "is-enabled", `a\X2d`},                 // systemd escapes are lower-case
		{"systemctl", "is-enabled", `\x2dfoo.service`},       // still no leading '-'-ish start
		{"systemctl", "is-enabled", "a\\x2d;reboot.service"}, // metacharacters stay out
		{"journalctl", "-u", "nginx", "-b", "--no-pager", "-o", "short-iso", "-n", "0"},
		{"journalctl", "-u", "nginx", "-b", "--no-pager", "-o", "short-iso", "-n", "99999"},
		{"journalctl", "-u", "nginx", "-b", "--no-pager", "-o", "short-iso", "-n", "-1"},
		{"journalctl", "-u", "nginx", "-b", "--no-pager", "-o", "json", "-n", "10"},
		{"journalctl", "-t", "-sync", "--no-pager", "-o", "short-iso", "-n", "300"},
		{"journalctl", "-t", "a b", "--no-pager", "-o", "short-iso", "-n", "300"},
		{"journalctl", "-t", "x", "--no-pager", "-o", "short-iso", "-n", "300", "--vacuum-size=1M"},
		// binary given as a path, or with whitespace
		{"/usr/bin/systemctl", "is-enabled", "nginx"},
		{"./dmesg", "-T"},
		{"dmesg ", "-T"},
		{""},
	}
	for _, c := range cases {
		err := Check(c[0], c[1:]...)
		if !errors.Is(err, ErrNotAllowed) {
			t.Errorf("Check(%q) = %v, want ErrNotAllowed", c, err)
		}
	}
}

func TestCheckAcceptsAllowListed(t *testing.T) {
	cases := [][]string{
		{"systemctl", "list-units", "--type=service", "--state=failed", "--no-legend", "--plain", "--no-pager"},
		{"systemctl", "is-enabled", "nginx.service"},
		{"systemctl", "is-enabled", "getty@tty1.service"},
		// systemd's escaped unit names
		{"systemctl", "is-enabled", `systemd-fsck@dev-disk-by\x2duuid-3f2c1a7e\x2d9b1d\x2d4c55\x2d8e0f\x2d2a6b7c8d9e0f.service`},
		{"journalctl", "-u", `openvpn-client@my\x2dvpn.service`, "-b", "--no-pager", "-o", "short-iso", "-n", "20"},
		{"systemctl", "is-enabled", `mnt-my\x20disk.mount`},
		{"journalctl", "-k", "-b", "--no-pager", "-o", "short-iso", "-n", "5000"},
		{"journalctl", "-u", "mysql.service", "-b", "--no-pager", "-o", "short-iso", "-n", "20"},
		{"dmesg", "-T"},
		{"journalctl", "-t", "sync-invoices", "--no-pager", "-o", "short-iso", "-n", "300"},
	}
	for _, c := range cases {
		if err := Check(c[0], c[1:]...); err != nil {
			t.Errorf("Check(%q) = %v, want nil", c, err)
		}
	}
}

func TestRunnerRefusesBeforeExecuting(t *testing.T) {
	// A fake "rm" that would leave a marker if it were ever executed.
	dir := t.TempDir()
	marker := filepath.Join(dir, "executed")
	writeScript(t, dir, "rm", "#!/bin/sh\ntouch "+marker+"\n")
	r := NewRunner()
	r.BinDirs = []string{dir}
	if _, err := r.Run(context.Background(), "rm", "-rf", "/"); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("Run(rm) = %v, want ErrNotAllowed", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("non-allow-listed command was executed")
	}
}

func TestRunnerExecutesAllowedWithCleanEnv(t *testing.T) {
	dir := t.TempDir()
	writeScript(t, dir, "dmesg", "#!/bin/sh\necho \"args=$*\"\necho \"secret=${ONDUTY_TEST_SECRET:-unset}\"\necho oops >&2\nexit 3\n")
	t.Setenv("ONDUTY_TEST_SECRET", "s3cr3t")
	r := NewRunner()
	r.BinDirs = []string{dir}
	res, err := r.Run(context.Background(), "dmesg", "-T")
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 3 || !strings.Contains(res.Stdout, "args=-T") || res.Stderr != "oops\n" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if !strings.Contains(res.Stdout, "secret=unset") {
		t.Fatal("parent environment leaked into the command")
	}
}

func TestRunnerIgnoresPATH(t *testing.T) {
	dir := t.TempDir()
	writeScript(t, dir, "dmesg", "#!/bin/sh\necho hijacked\n")
	t.Setenv("PATH", dir)
	r := NewRunner()
	r.BinDirs = []string{t.TempDir()} // empty fixed dir
	if _, err := r.Run(context.Background(), "dmesg", "-T"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Run with binary only on $PATH = %v, want ErrNotFound", err)
	}
}

func TestRunnerCapsOutput(t *testing.T) {
	dir := t.TempDir()
	writeScript(t, dir, "dmesg", "#!/bin/sh\ni=0; while [ $i -lt 2000 ]; do echo 0123456789; i=$((i+1)); done\n")
	r := NewRunner()
	r.BinDirs, r.MaxOutput = []string{dir}, 100
	res, err := r.Run(context.Background(), "dmesg", "-T")
	if err != nil {
		t.Fatal(err)
	}
	// At most the cap, whole lines only (the newest), flagged as truncated.
	if len(res.Stdout) > 100 || len(res.Stdout) < 90 || !res.Truncated || res.Stdout[0] != '0' || !strings.HasSuffix(res.Stdout, "0123456789\n") {
		t.Fatalf("captured %d bytes, truncated=%v: %q", len(res.Stdout), res.Truncated, res.Stdout)
	}
}

func writeScript(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestCapWriterKeepsTail: on overflow the newest output is kept (kernel
// log, postqueue's final summary), from a line boundary, and flagged.
func TestCapWriterKeepsTail(t *testing.T) {
	var w capWriter
	w.max = 100
	for i := 0; i < 50; i++ {
		_, _ = w.Write([]byte(fmt.Sprintf("old line %02d xxxxxxxxxxxx\n", i)))
	}
	_, _ = w.Write([]byte("-- 4096 Kbytes in 5012 Requests.\n"))
	out := w.String()
	if !w.dropped || !strings.HasSuffix(out, "-- 4096 Kbytes in 5012 Requests.\n") || len(out) > 100 {
		t.Fatalf("dropped=%v out=%q", w.dropped, out)
	}
	if !strings.HasPrefix(out, "old line ") {
		t.Errorf("does not start at a line boundary: %q", out)
	}
	var small capWriter
	small.max = 100
	_, _ = small.Write([]byte("a\nb\n"))
	if small.String() != "a\nb\n" || small.dropped {
		t.Errorf("small output changed: %q", small.String())
	}
	var big capWriter
	big.max = 10
	_, _ = big.Write([]byte("0123456789\nabcdefgh\n")) // one write larger than the cap
	if big.String() != "abcdefgh\n" {
		t.Errorf("single large write: %q", big.String())
	}
}
