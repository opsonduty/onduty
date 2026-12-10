package collect

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Visibility records what onduty could not see, so a report never presents
// "nothing found" when the truth is "not allowed to look". Safe for
// concurrent use; a nil *Visibility ignores everything.
type Visibility struct {
	mu     sync.Mutex
	paths  map[string]bool
	limits map[string]bool
	procs  map[string]bool // pids whose /proc/<pid> files were denied
}

// procPathRe matches per-process paths (/proc/1234/fd, /proc/1234/cmdline).
// As non-root every other user's process denies these: one entry per pid
// would bury the paths that matter, so they are counted as one line.
var procPathRe = regexp.MustCompile(`^/proc/(\d+)/`)

// NewVisibility returns an empty recorder.
func NewVisibility() *Visibility {
	return &Visibility{paths: map[string]bool{}, limits: map[string]bool{}, procs: map[string]bool{}}
}

// deniedIfPermission records p when err is a permission error.
func (v *Visibility) deniedIfPermission(p string, err error) {
	if v == nil || err == nil || !(errors.Is(err, fs.ErrPermission)) {
		return
	}
	v.mu.Lock()
	if m := procPathRe.FindStringSubmatch(p); m != nil {
		v.procs[m[1]] = true
	} else {
		v.paths[p] = true
	}
	v.mu.Unlock()
}

// limit records a sentence describing a blind spot.
func (v *Visibility) limit(s string) {
	if v == nil {
		return
	}
	v.mu.Lock()
	v.limits[s] = true
	v.mu.Unlock()
}

// Snapshot returns the unreadable paths and the limits, sorted.
func (v *Visibility) Snapshot() (paths, limits []string) {
	if v == nil {
		return nil, nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	for p := range v.paths {
		paths = append(paths, p)
	}
	for l := range v.limits {
		limits = append(limits, l)
	}
	if n := len(v.procs); n > 0 {
		limits = append(limits, fmt.Sprintf("processes: the open files of %d process(es) of other users could not be read (/proc/<pid>/fd), so files and ports they hold cannot be named", n))
	}
	sort.Strings(paths)
	sort.Strings(limits)
	return paths, limits
}

// journalLimited reports (and records) when journalctl ran but could only
// see part of the journal: it exits 0 in that case, so the output alone
// would look like "no such messages".
func journalLimited(env *Env, res Result) bool {
	if strings.Contains(res.Stderr, "insufficient permissions") ||
		strings.Contains(res.Stderr, "not seeing messages from other users and the system") {
		env.vis().limit("journal: only this user's messages are visible (needs root or the adm / systemd-journal group); kernel and service logs from journald are missing")
		return true
	}
	return false
}

func (e *Env) vis() *Visibility {
	if e == nil {
		return nil
	}
	return e.Vis
}
