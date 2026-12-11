package collect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ErrNotAllowed is returned for any command not on the allow-list.
var ErrNotAllowed = errors.New("command not on the read-only allow-list")

// ErrNotFound is returned when an allowed command is not installed.
var ErrNotFound = errors.New("command not installed")

// Commander runs allow-listed commands.
type Commander interface {
	Run(ctx context.Context, name string, args ...string) (Result, error)
}

// Result of a command. A non-zero exit is not an error: read ExitCode.
type Result struct {
	Cmd      string // display form, "$ name args..."
	Stdout   string
	Stderr   string
	ExitCode int
	// Truncated: stdout was over the cap; Stdout holds its last part,
	// starting at a line boundary.
	Truncated bool
}

// Placeholders an allow-list entry may use for variable arguments.
var placeholders = map[string]*regexp.Regexp{
	// systemd unit names: no leading '-', no shell or path metacharacters.
	// systemd escapes other bytes as \xNN ("systemd-fsck@dev-disk-by\x2duuid-
	// ....service"); only that exact form is allowed. Arguments never pass
	// through a shell, so the backslash is literal.
	"{unit}": regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9@._:-]|\\x[0-9a-f]{2}){0,127}$`),
	// line counts for journalctl -n.
	"{n}": regexp.MustCompile(`^[1-9][0-9]{0,3}$`),
	// syslog identifiers (logger -t, systemd-cat -t) of cron jobs.
	"{tag}": regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`),
	// fail2ban jail names.
	"{jail}": regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`),
}

// allowList is the complete set of commands onduty may run. Every entry is
// read-only. Arguments must match exactly (or match a placeholder); extra,
// missing or reordered arguments are rejected.
var allowList = []struct {
	name string
	args []string
}{
	{"systemctl", []string{"list-units", "--type=service", "--state=failed", "--no-legend", "--plain", "--no-pager"}},
	{"systemctl", []string{"is-enabled", "{unit}"}},
	{"journalctl", []string{"-k", "-b", "--no-pager", "-o", "short-iso", "-n", "{n}"}},
	{"journalctl", []string{"-u", "{unit}", "-b", "--no-pager", "-o", "short-iso", "-n", "{n}"}},
	// What a cron job sent to syslog with logger -t <tag>.
	{"journalctl", []string{"-t", "{tag}", "--no-pager", "-o", "short-iso", "-n", "{n}"}},
	{"dmesg", []string{"-T"}},
	// Mail queue size, for when the spool is not readable as this user.
	{"postqueue", []string{"-p"}},
	{"exim", []string{"-bpc"}},
	{"exim4", []string{"-bpc"}},
	// Clock state from the local time daemon / systemd (no network traffic).
	{"chronyc", []string{"-n", "tracking"}},
	{"timedatectl", []string{"show"}},
	// fail2ban's ban lists, from the local server socket.
	{"fail2ban-client", []string{"status"}},
	{"fail2ban-client", []string{"status", "{jail}"}},
	// Container names, to attribute OOM kills in container cgroups. Lists
	// containers only; needs access to the Docker socket.
	{"docker", []string{"ps", "-a", "--no-trunc", "--format", "{{.ID}} {{.Names}}"}},
}

// Check reports whether name+args is on the allow-list.
func Check(name string, args ...string) error {
	if name == "" || strings.ContainsAny(name, "/\\ \t\n") {
		return fmt.Errorf("%w: %q", ErrNotAllowed, name)
	}
	for _, e := range allowList {
		if e.name != name || len(e.args) != len(args) {
			continue
		}
		ok := true
		for i, want := range e.args {
			if re, isPH := placeholders[want]; isPH {
				ok = re.MatchString(args[i])
			} else {
				ok = args[i] == want
			}
			if !ok {
				break
			}
		}
		if ok {
			return nil
		}
	}
	return fmt.Errorf("%w: %s", ErrNotAllowed, display(name, args))
}

func display(name string, args []string) string {
	return "$ " + strings.TrimSpace(name+" "+strings.Join(args, " "))
}

// Runner executes allow-listed commands directly (never via a shell),
// resolving binaries only from fixed system directories, with a clean
// environment, a timeout and a cap on captured output.
type Runner struct {
	BinDirs   []string
	Timeout   time.Duration
	MaxOutput int
}

// NewRunner returns a Runner with safe defaults.
func NewRunner() *Runner {
	return &Runner{
		BinDirs:   []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"},
		Timeout:   10 * time.Second,
		MaxOutput: 1 << 20,
	}
}

func (r *Runner) resolve(name string) (string, error) {
	for _, d := range r.BinDirs {
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("%w: %s", ErrNotFound, name)
}

// Run executes name+args if, and only if, it is on the allow-list.
func (r *Runner) Run(ctx context.Context, name string, args ...string) (Result, error) {
	res := Result{Cmd: display(name, args), ExitCode: -1}
	if err := Check(name, args...); err != nil {
		return res, err
	}
	bin, err := r.resolve(name)
	if err != nil {
		return res, err
	}
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = []string{
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin",
		"LC_ALL=C",
		"SYSTEMD_PAGER=",
		"SYSTEMD_COLORS=0",
		"PAGER=cat",
	}
	cmd.Dir = "/"
	cmd.Stdin = nil
	var stdout, stderr capWriter
	stdout.max, stderr.max = r.MaxOutput, 64<<10
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	err = cmd.Run()
	res.Stdout, res.Stderr = stdout.String(), stderr.String()
	res.Truncated = stdout.dropped
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		res.ExitCode = 0
	case ctx.Err() != nil:
		return res, fmt.Errorf("%s: timed out after %s", res.Cmd, r.Timeout)
	case errors.As(err, &exitErr):
		res.ExitCode = exitErr.ExitCode()
	default:
		return res, fmt.Errorf("%s: %w", res.Cmd, err)
	}
	return res, nil
}

// capWriter keeps the last max bytes written and drops older ones. Every
// allow-listed command prints what matters last (the newest kernel log and
// journal lines, postqueue's "-- N Kbytes in M Requests." summary), so on
// overflow the tail is kept, cut at a line boundary. The buffer is a named
// field, not embedded: embedding would promote bytes.Buffer.ReadFrom and
// io.Copy would use it, bypassing the cap.
type capWriter struct {
	buf     []byte
	max     int
	dropped bool
}

func (w *capWriter) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) > w.max {
		p, w.dropped = p[len(p)-w.max:], true
	}
	w.buf = append(w.buf, p...)
	if len(w.buf) > 2*w.max { // trim rarely: amortised O(1) per byte
		w.buf, w.dropped = append(w.buf[:0:0], w.buf[len(w.buf)-w.max:]...), true
	}
	return n, nil
}

func (w *capWriter) String() string {
	b := w.buf
	if len(b) > w.max {
		b, w.dropped = b[len(b)-w.max:], true
	}
	if w.dropped {
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:] // the first line is partial
		}
	}
	return string(b)
}
