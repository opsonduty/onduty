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
var readPrefixes = []string{"/proc", "/sys/fs/cgroup", "/etc", "/var/log", "/usr/lib/os-release", "/usr/local/etc/php-fpm.d", "/usr/local/etc/php-fpm.conf",
	// where /etc/resolv.conf points with systemd-resolved, NetworkManager, resolvconf
	"/run/systemd/resolve", "/run/NetworkManager/resolv.conf", "/run/NetworkManager/no-stub-resolv.conf", "/run/resolvconf/resolv.conf",
	// ... with netconfig (openSUSE/SLES), connman, WSL
	"/run/netconfig/resolv.conf", "/run/connman/resolv.conf", "/mnt/wsl/resolv.conf",
	// who is logged in (binary utmp records: user, tty, remote host)
	"/run/utmp", "/var/run/utmp",
	// crontabs of users (root-only directory)
	"/var/spool/cron",
	// package-manager state: an interrupted dpkg, dnf/yum lock pid files
	"/var/lib/dpkg/updates", "/var/lib/dnf/rpmdb_lock.pid", "/var/cache/dnf/metadata_lock.pid", "/var/cache/dnf/download_lock.pid", "/run/yum.pid", "/var/run/yum.pid",
	// local mailboxes, where cron mails job output nobody reads. Only
	// cron's own messages are parsed (see cronMailboxes); other mail is
	// skipped unread and never quoted.
	"/var/mail", "/var/spool/mail",
}

// Where the scripts cron jobs run may live. ReadScript reads only the
// script a crontab names, only if it is a "#!" script, to find the files
// it writes; none of its text is ever quoted in a report (scripts can hold
// passwords).
var scriptPrefixes = []string{"/usr/local", "/opt", "/srv", "/root", "/home", "/etc", "/usr/share", "/usr/lib", "/var/lib"}

// maxScript is the most of a script ReadScript reads.
const maxScript = 64 << 10

// Extra paths collectors may stat (existence checks only, never read).
var statPrefixes = []string{"/usr/sbin", "/usr/bin", "/sbin", "/bin", "/usr/libexec"}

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
	b, off, err := r.tail(p, n)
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

// TailRaw reads the last n bytes of p as they are (binary files such as
// wtmp: n should be a multiple of the record size).
func (r *FileReader) TailRaw(p string, n int64) ([]byte, error) {
	b, _, err := r.tail(p, n)
	return b, err
}

func (r *FileReader) tail(p string, n int64) ([]byte, int64, error) {
	f, err := r.open(p)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	off := st.Size() - n
	if off > 0 {
		if _, err := f.Seek(off, io.SeekStart); err != nil {
			return nil, 0, err
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, n))
	return b, off, err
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

// ReadScript reads the first 64 KiB of a "#!" script under scriptPrefixes
// (and not on the deny-list); anything else is an error.
func (r *FileReader) ReadScript(p string) ([]byte, error) {
	real, err := r.resolve(p, scriptPrefixes)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(real, os.O_RDONLY, 0)
	r.Vis.deniedIfPermission(filepath.Clean(p), err)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxScript))
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(string(b), "#!") {
		return nil, fmt.Errorf("%s: not a script", p)
	}
	return b, nil
}

// ListMeta returns the metadata (lstat) of the entries of directory dir,
// at most max of them. Like StatMeta it works on any absolute path and
// never opens a file.
func (r *FileReader) ListMeta(dir string, max int) ([]fs.FileInfo, error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("%w: %q is not absolute", ErrPathNotAllowed, dir)
	}
	base := filepath.Join(r.Root, filepath.Clean(dir))
	f, err := os.Open(base)
	r.Vis.deniedIfPermission(filepath.Clean(dir), err)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	ents, err := f.ReadDir(max)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	var out []fs.FileInfo
	for _, e := range ents {
		if info, err := e.Info(); err == nil {
			out = append(out, info)
		}
	}
	return out, nil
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

// Readlink returns the target of the symlink p itself (never following it),
// e.g. /proc/<pid>/fd/<n> -> "socket:[1234]" or "/data/app.log".
func (r *FileReader) Readlink(p string) (string, error) {
	if err := CheckPath(p, readPrefixes); err != nil {
		return "", err
	}
	t, err := os.Readlink(filepath.Join(r.Root, filepath.Clean(p)))
	r.Vis.deniedIfPermission(filepath.Clean(p), err)
	return t, err
}

// StatFD stats the file an open descriptor (/proc/<pid>/fd/<n>) points to,
// even if it was deleted. Metadata only: the file is never opened.
func (r *FileReader) StatFD(p string) (fs.FileInfo, error) {
	c := filepath.Clean(p)
	if ok, _ := filepath.Match("/proc/*/fd/*", c); !ok {
		return nil, fmt.Errorf("%w: %s is not /proc/<pid>/fd/<n>", ErrPathNotAllowed, p)
	}
	return os.Stat(filepath.Join(r.Root, c))
}

// StatMeta lstats any absolute path. Metadata only (size, times, device).
func (r *FileReader) StatMeta(p string) (fs.FileInfo, error) {
	if !filepath.IsAbs(p) {
		return nil, fmt.Errorf("%w: %q is not absolute", ErrPathNotAllowed, p)
	}
	st, err := os.Lstat(filepath.Join(r.Root, filepath.Clean(p)))
	r.Vis.deniedIfPermission(filepath.Clean(p), err)
	return st, err
}

// ErrWalkBudget is returned by WalkMeta when it stopped early.
var ErrWalkBudget = errors.New("walk budget exhausted")

// WalkMeta visits regular files under dir with their metadata (like
// find -xdev -type f), without reading any file content, following no
// symlinks and staying on dir's device. It stops after maxEntries entries
// or when deadline returns true (ErrWalkBudget). Unreadable directories
// below dir are skipped; an unreadable dir itself is an error.
func (r *FileReader) WalkMeta(dir string, maxEntries int, deadline func() bool, fn func(p string, info fs.FileInfo)) error {
	return r.walkMeta(dir, maxEntries, deadline, false, fn)
}

// WalkMetaAll is WalkMeta for every entry, not only regular files:
// directories, symlinks, sockets, device nodes (everything that uses an
// inode), except dir itself.
func (r *FileReader) WalkMetaAll(dir string, maxEntries int, deadline func() bool, fn func(p string, info fs.FileInfo)) error {
	return r.walkMeta(dir, maxEntries, deadline, true, fn)
}

func (r *FileReader) walkMeta(dir string, maxEntries int, deadline func() bool, all bool, fn func(p string, info fs.FileInfo)) error {
	root, err := r.StatMeta(dir)
	if err != nil {
		return err
	}
	dev, _ := devOf(root)
	n := 0
	base := filepath.Join(r.Root, filepath.Clean(dir))
	return filepath.WalkDir(base, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			if full == base { // the root itself is unreadable: say so, never "empty"
				r.Vis.deniedIfPermission(filepath.Clean(dir), err)
				return err
			}
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		n++
		if n > maxEntries || (deadline != nil && n%256 == 0 && deadline()) {
			return ErrWalkBudget
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		logical := filepath.Clean("/" + strings.TrimPrefix(strings.TrimPrefix(full, r.Root), "/"))
		if d.IsDir() {
			if dd, ok := devOf(info); ok && dd != dev {
				return fs.SkipDir
			}
			if all && full != base {
				fn(logical, info)
			}
			return nil
		}
		if !all && !info.Mode().IsRegular() {
			return nil
		}
		fn(logical, info)
		return nil
	})
}
