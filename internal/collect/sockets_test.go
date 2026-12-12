package collect

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// symlink adds a symlink inside a fixture root (fd links in /proc/<pid>/fd).
func symlink(t *testing.T, r *FileReader, p, target string) {
	t.Helper()
	full := filepath.Join(r.Root, p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, full); err != nil {
		t.Fatal(err)
	}
}

const tcpHeader = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"

func TestParseHexAddr(t *testing.T) {
	ip, port, ok := parseHexAddr("0100007F:0050")
	if !ok || ip.String() != "127.0.0.1" || port != 80 {
		t.Fatalf("got %v %d %v", ip, port, ok)
	}
	ip, port, ok = parseHexAddr("00000000000000000000000001000000:0CEA")
	if !ok || ip.String() != "::1" || port != 3306 {
		t.Fatalf("got %v %d %v", ip, port, ok)
	}
}

func TestConflictPort(t *testing.T) {
	cases := []struct {
		lines []string
		want  int
	}{
		{[]string{`2026/12/10 [emerg] 9#9: bind() to 0.0.0.0:8080 failed (98: Address already in use)`}, 8080},
		{[]string{`[core:emerg] (98)Address already in use: AH00072: make_sock: could not bind to address [::]:443`}, 443},
		{[]string{`[ERROR] Can't start server: Bind on TCP/IP port: Address already in use`, `[ERROR] Do you already have another mysqld server running on port: 3307 ?`}, 3307},
		{[]string{`[emerg] still could not bind() Address already in use`}, 80}, // default
		// a time of day is not an address:port
		{[]string{`2026/12/10 15:32:27 [emerg] 93#93: bind() to 0.0.0.0:8081 failed (98: Address already in use)`}, 8081},
		{[]string{`2026/12/10 15:32:27 [emerg] 93#93: bind() to [::]:8443 failed (98: Address already in use)`}, 8443},
		// nginx 1.18 on glibc 2.32+ (Ubuntu 22.04) has no text for errno 98
		{[]string{`2026/12/12 21:16:47 [emerg] 78#78: bind() to 0.0.0.0:8082 failed (98: Unknown error)`, `[emerg] 78#78: still could not bind()`}, 8082},
	}
	for _, c := range cases {
		if got, ok := conflictPort(c.lines, []int{80}); !ok || got != c.want {
			t.Errorf("%q: got %d %v, want %d", c.lines, got, ok, c.want)
		}
	}
	if _, ok := conflictPort([]string{"[emerg] unknown directive"}, []int{80}); ok {
		t.Error("no conflict without 'Address already in use'")
	}
	// another errno, or a 98 that is not an errno, is not a port conflict
	for _, l := range []string{
		`[emerg] 78#78: bind() to 0.0.0.0:80 failed (13: Permission denied)`,
		`[error] 12#12: *98 open() "/var/www/x" failed (2: No such file or directory)`,
		`upstream 10.0.0.98:8080 timed out (110: Connection timed out)`,
	} {
		if _, ok := conflictPort([]string{l}, []int{80}); ok {
			t.Errorf("%q: not a port conflict", l)
		}
	}
}

func TestServiceDownNamesPortHolder(t *testing.T) {
	env := testEnv(t, map[string]string{
		"/usr/sbin/nginx":          "ELF",
		"/proc/1/comm":             "sleep\n",
		"/proc/77/comm":            "apache2\n",
		"/proc/77/cmdline":         "/usr/sbin/apache2\x00-k\x00start\x00",
		"/var/log/nginx/error.log": "2026/12/10 10:00:00 [emerg] 9#9: bind() to 0.0.0.0:80 failed (98: Address already in use)\n",
		"/proc/net/tcp": tcpHeader +
			"   0: 00000000:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 4242 1\n" +
			"   1: 0100007F:0CEA 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 5151 1\n",
	}, fakeRunner{})
	symlink(t, env.Files, "/proc/77/fd/3", "/var/log/apache2/access.log")
	symlink(t, env.Files, "/proc/77/fd/4", "socket:[4242]")
	symlink(t, env.Files, "/proc/1/fd/0", "/dev/null")
	f := collectServices(context.Background(), env)
	if len(f.Records) != 1 {
		t.Fatalf("got %d records", len(f.Records))
	}
	r := f.Records[0].Fields
	if r["port"] != 80 || r["port_holder"] != "apache2 (pid 77)" {
		t.Fatalf("record: %v", r)
	}
	last := f.Records[0].Evidence[len(f.Records[0].Evidence)-1]
	if !strings.Contains(last.Excerpt, "LISTEN 0.0.0.0:80") || !strings.Contains(last.Excerpt, "/usr/sbin/apache2 -k start") {
		t.Errorf("evidence: %+v", last)
	}
}
