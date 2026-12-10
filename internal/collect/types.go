// Package collect gathers read-only facts about the local machine.
//
// Every command goes through Runner (exact-argv allow-list) and every file
// read goes through FileReader (path allow-list + deny-list). Collectors never
// write, restart, kill or delete anything; guard_test.go enforces that no file
// in this package other than runner.go can execute processes or write files.
package collect

import (
	"context"
	"fmt"
	"os"
	"sort"
	"sync"
	"syscall"
	"time"
)

// Evidence is a piece of raw output backing a fact: where it came from and an excerpt.
type Evidence struct {
	Source  string `json:"source"`  // "$ journalctl -k ..." or a file path
	Excerpt string `json:"excerpt"` // verbatim (possibly trimmed) output
}

// Record is one observation (a mount, a process, a certificate...).
type Record struct {
	Fields   map[string]any `json:"fields"`
	Evidence []Evidence     `json:"evidence,omitempty"`
}

// Status says whether a collector could do its job on this machine.
type Status string

// Collector statuses.
const (
	StatusOK          Status = "ok"
	StatusUnavailable Status = "unavailable" // tool/file absent or not permitted: not an error
	StatusError       Status = "error"
)

// Fact is the output of one collector.
type Fact struct {
	Name    string   `json:"name"`
	Status  Status   `json:"status"`
	Note    string   `json:"note,omitempty"`
	Records []Record `json:"records"`
}

func newFact(name string) *Fact { return &Fact{Name: name, Status: StatusOK, Records: []Record{}} }

func (f *Fact) add(fields map[string]any, ev ...Evidence) {
	f.Records = append(f.Records, Record{Fields: fields, Evidence: ev})
}

func (f *Fact) unavailable(format string, a ...any) *Fact {
	f.Status, f.Note = StatusUnavailable, fmt.Sprintf(format, a...)
	return f
}

func (f *Fact) fail(err error) *Fact {
	f.Status, f.Note = StatusError, err.Error()
	return f
}

// Facts maps fact name to fact.
type Facts map[string]*Fact

// Names returns the fact names, sorted.
func (fs Facts) Names() []string {
	n := make([]string, 0, len(fs))
	for k := range fs {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}

// FSStat is the subset of statfs(2) we use.
type FSStat struct {
	Blocks, Bfree, Bavail, Bsize, Files, Ffree uint64
}

// Env is everything a collector may touch. Tests swap in fakes.
type Env struct {
	Runner  Commander
	Files   *FileReader
	Statfs  func(path string) (FSStat, error) // read-only metadata syscall
	Sleep   func(ctx context.Context, d time.Duration) error
	Now     func() time.Time
	SelfPID int
	// CPUSample is how long process CPU usage is sampled for.
	CPUSample time.Duration
	// DiskSample is the gap between the two filesystem usage samples that
	// detect a disk filling up (0: one sample, no growth detection).
	DiskSample time.Duration
	// DNSProbe sends one DNS query to a nameserver; nil disables DNS checks.
	DNSProbe func(ctx context.Context, server string) error
	// Offline skips every check that sends packets off the box (the DNS
	// queries); local checks still run.
	Offline bool
	// Vis records what could not be seen (permissions). May be nil.
	Vis *Visibility
}

// DefaultEnv returns an Env for the real machine.
func DefaultEnv() *Env {
	vis := NewVisibility()
	return &Env{
		Vis:        vis,
		Runner:     NewRunner(),
		Files:      &FileReader{Vis: vis},
		Statfs:     statfs,
		Sleep:      sleepCtx,
		Now:        time.Now,
		SelfPID:    os.Getpid(),
		CPUSample:  time.Second,
		DiskSample: 5 * time.Second,
		DNSProbe:   dnsProbe,
	}
}

func statfs(path string) (FSStat, error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return FSStat{}, err
	}
	return FSStat{Blocks: s.Blocks, Bfree: s.Bfree, Bavail: s.Bavail, Bsize: uint64(s.Bsize), Files: s.Files, Ffree: s.Ffree}, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Collector produces one Fact.
type Collector struct {
	Name string
	Fn   func(ctx context.Context, env *Env) *Fact
}

// Default returns the built-in collectors.
func Default() []Collector {
	return []Collector{
		{"host", collectHost},
		{"filesystems", collectFilesystems},
		{"memory", collectMemory},
		{"oom_kills", collectOOMKills},
		{"processes", collectProcesses},
		{"load", collectLoad},
		{"systemd_failed", collectSystemdFailed},
		{"services", collectServices},
		{"certs", collectCerts},
		{"mysql", collectMySQL},
		{"php_fpm", collectPHPFPM},
		{"mail_queue", collectMailQueue},
		{"dns", collectDNS},
		{"zombies", collectZombies},
		{"pkg_locks", collectPkgLocks},
		{"time_sync", collectTimeSync},
		{"fail2ban", collectFail2ban},
		{"cron", collectCron},
		{"webroot", collectWebroot},
	}
}

// RunAll runs collectors concurrently. A collector that panics yields an
// error fact; it never takes the run down.
func RunAll(ctx context.Context, env *Env, cs []Collector) Facts {
	out := make(Facts, len(cs))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, c := range cs {
		wg.Add(1)
		go func(c Collector) {
			defer wg.Done()
			var f *Fact
			func() {
				defer func() {
					if r := recover(); r != nil {
						f = newFact(c.Name).fail(fmt.Errorf("collector panicked: %v", r))
					}
				}()
				f = c.Fn(ctx, env)
			}()
			if f == nil {
				f = newFact(c.Name)
			}
			f.Name = c.Name
			mu.Lock()
			out[c.Name] = f
			mu.Unlock()
		}(c)
	}
	wg.Wait()
	return out
}
