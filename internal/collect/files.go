package collect

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrPathNotAllowed is returned for paths outside the read allow-list or on the deny-list.
var ErrPathNotAllowed = errors.New("path not on the read-only allow-list")

// Paths collectors may read.
var readPrefixes = []string{"/proc", "/sys/fs/cgroup", "/etc", "/var/log", "/usr/lib/os-release"}

// Extra paths collectors may stat (existence checks only, never read).
var statPrefixes = []string{"/usr/sbin", "/usr/bin", "/sbin", "/bin"}

// Paths that are never read even though their prefix is allowed: they hold
// secrets onduty has no business looking at.
var denyGlobs = []string{
	"/etc/shadow*", "/etc/gshadow*", "/etc/sudoers*", "/etc/sudoers.d/*",
	"/etc/ssh/ssh_host_*", "/etc/security/opasswd",
	"/proc/*/environ", "/proc/*/task/*/environ", "/proc/*/mem", "/proc/*/task/*/mem",
	"/proc/kcore", "/proc/kmem",
}

// FileReader reads files read-only, after checking both the requested path
// and its symlink-resolved target against the allow/deny lists.
// Root, if set, is prepended to every path (used by tests with fixture trees).
type FileReader struct {
	Root     string
	MaxBytes int64       // per ReadFile; default 4 MiB
	Vis      *Visibility // records permission-denied paths; may be nil
}

func hasPrefix(p string, prefixes []string) bool {
	for _, pre := range prefixes {
		if p == pre || strings.HasPrefix(p, pre+"/") {
			return true
		}
	}
	return false
}

func denied(p string) bool {
	for _, g := range denyGlobs {
		if ok, _ := filepath.Match(g, p); ok {
			return true
		}
	}
	base := strings.ToLower(filepath.Base(p))
	return strings.Contains(base, "privkey") || strings.HasSuffix(base, ".key") || strings.HasPrefix(base, "id_rsa") || strings.HasPrefix(base, "id_ed25519")
}

// CheckPath validates a logical path against the allow/deny lists without touching disk.
func CheckPath(p string, prefixes []string) error {
	if !filepath.IsAbs(p) {
		return fmt.Errorf("%w: %q is not absolute", ErrPathNotAllowed, p)
	}
	c := filepath.Clean(p)
	if !hasPrefix(c, prefixes) || denied(c) {
		return fmt.Errorf("%w: %s", ErrPathNotAllowed, p)
	}
	return nil
}

// resolve checks p, follows symlinks, and checks the real target again.
func (r *FileReader) resolve(p string, prefixes []string) (string, error) {
	if err := CheckPath(p, prefixes); err != nil {
		return "", err
	}
	root := r.Root
	if root != "" {
		var err error
		if root, err = filepath.EvalSymlinks(root); err != nil {
			return "", err
		}
	}
	real, err := filepath.EvalSymlinks(filepath.Join(root, filepath.Clean(p)))
	if err != nil {
		r.Vis.deniedIfPermission(filepath.Clean(p), err)
		return "", err
	}
	logical := real
	if root != "" {
		rel, err := filepath.Rel(root, real)
		if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			return "", fmt.Errorf("%w: %s escapes via symlink", ErrPathNotAllowed, p)
		}
		logical = "/" + rel
	}
	if err := CheckPath(logical, prefixes); err != nil {
		return "", fmt.Errorf("%w (resolved from %s)", err, p)
	}
	return real, nil
}

func (r *FileReader) open(p string) (*os.File, error) {
	real, err := r.resolve(p, readPrefixes)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(real, os.O_RDONLY, 0)
	r.Vis.deniedIfPermission(filepath.Clean(p), err)
	return f, err
}

// ReadFile reads up to MaxBytes of p.
func (r *FileReader) ReadFile(p string) ([]byte, error) {
	f, err := r.open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	max := r.MaxBytes
	if max <= 0 {
		max = 4 << 20
	}
	return io.ReadAll(io.LimitReader(f, max))
}

// Tail reads the last n bytes of p (dropping a partial first line).
func (r *FileReader) Tail(p string, n int64) ([]byte, error) {
	f, err := r.open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	off := st.Size() - n
	if off > 0 {
		if _, err := f.Seek(off, io.SeekStart); err != nil {
			return nil, err
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, n))
	if err != nil {
		return nil, err
	}
	if off > 0 {
		if i := strings.IndexByte(string(b), '\n'); i >= 0 {
			b = b[i+1:]
		}
	}
	return b, nil
}

// ReadDir lists a directory under the read allow-list.
func (r *FileReader) ReadDir(p string) ([]fs.DirEntry, error) {
	real, err := r.resolve(p, readPrefixes)
	if err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(real)
	r.Vis.deniedIfPermission(filepath.Clean(p), err)
	return ents, err
}

// Exists reports whether p exists (read or stat allow-list).
func (r *FileReader) Exists(p string) bool {
	real, err := r.resolve(p, append(append([]string{}, readPrefixes...), statPrefixes...))
	if err != nil {
		return false
	}
	_, err = os.Stat(real)
	return err == nil
}
