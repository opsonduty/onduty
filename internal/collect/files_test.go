package collect

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// fixtureRoot builds a fake filesystem tree and returns a FileReader rooted at it.
func fixtureRoot(t *testing.T, files map[string]string) *FileReader {
	t.Helper()
	root := t.TempDir()
	for p, body := range files {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &FileReader{Root: root}
}

func TestFileReaderAllowAndDeny(t *testing.T) {
	r := fixtureRoot(t, map[string]string{
		"/proc/meminfo":               "MemTotal: 1 kB\n",
		"/proc/1/environ":             "AWS_SECRET=x",
		"/etc/shadow":                 "root:$6$hash",
		"/etc/ssl/shop/privkey.pem":   "-----BEGIN PRIVATE KEY-----",
		"/etc/ssl/shop/server.key":    "-----BEGIN PRIVATE KEY-----",
		"/etc/ssh/ssh_host_rsa_key":   "-----BEGIN OPENSSH PRIVATE KEY-----",
		"/etc/ssl/shop/fullchain.pem": "cert",
		"/home/u/.bash_history":       "mysql -p secret",
		"/root/.ssh/id_rsa":           "key",
		"/var/log/nginx/error.log":    "line",
	})
	allowed := []string{"/proc/meminfo", "/etc/ssl/shop/fullchain.pem", "/var/log/nginx/error.log"}
	for _, p := range allowed {
		if _, err := r.ReadFile(p); err != nil {
			t.Errorf("ReadFile(%s) = %v, want ok", p, err)
		}
	}
	denied := []string{
		"/proc/1/environ", "/etc/shadow", "/etc/ssl/shop/privkey.pem", "/etc/ssl/shop/server.key",
		"/etc/ssh/ssh_host_rsa_key", "/home/u/.bash_history", "/root/.ssh/id_rsa",
		"/proc/../etc/shadow", "/var/log/../../root/.ssh/id_rsa", "/etc/../home/u/.bash_history",
		"relative/path", "", "/", "/procfoo/x", "/etcetera/x",
	}
	for _, p := range denied {
		if _, err := r.ReadFile(p); !errors.Is(err, ErrPathNotAllowed) {
			t.Errorf("ReadFile(%q) = %v, want ErrPathNotAllowed", p, err)
		}
	}
}

func TestFileReaderSymlinkEscape(t *testing.T) {
	r := fixtureRoot(t, map[string]string{
		"/etc/shadow":   "root:$6$hash",
		"/home/u/notes": "private",
	})
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("host secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{
		"/var/log/to-shadow":  filepath.Join(r.Root, "etc/shadow"),
		"/var/log/to-home":    filepath.Join(r.Root, "home/u/notes"),
		"/etc/to-outside":     outside,
		"/proc/self-relative": "../home/u/notes",
	}
	for link, target := range links {
		full := filepath.Join(r.Root, link)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, full); err != nil {
			t.Fatal(err)
		}
		if _, err := r.ReadFile(link); !errors.Is(err, ErrPathNotAllowed) {
			t.Errorf("ReadFile(%s -> %s) = %v, want ErrPathNotAllowed", link, target, err)
		}
	}
}

func TestFileReaderStatOnlyPrefixes(t *testing.T) {
	r := fixtureRoot(t, map[string]string{"/usr/sbin/nginx": "ELF"})
	if !r.Exists("/usr/sbin/nginx") {
		t.Error("Exists(/usr/sbin/nginx) should be allowed")
	}
	if _, err := r.ReadFile("/usr/sbin/nginx"); !errors.Is(err, ErrPathNotAllowed) {
		t.Errorf("reading a stat-only path = %v, want ErrPathNotAllowed", err)
	}
}

func TestTailDropsPartialLine(t *testing.T) {
	r := fixtureRoot(t, map[string]string{"/var/log/app.log": "first line\nsecond line\nthird\n"})
	b, err := r.Tail("/var/log/app.log", 10)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "third\n" {
		t.Fatalf("Tail = %q", b)
	}
}
