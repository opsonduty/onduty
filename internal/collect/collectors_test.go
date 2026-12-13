package collect

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"
)

// fakeRunner answers allow-listed commands from a table; anything else errors.
type fakeRunner map[string]Result

func (f fakeRunner) Run(_ context.Context, name string, args ...string) (Result, error) {
	if err := Check(name, args...); err != nil {
		return Result{}, err
	}
	key := strings.TrimSpace(name + " " + strings.Join(args, " "))
	if r, ok := f[key]; ok {
		r.Cmd = "$ " + key
		return r, nil
	}
	return Result{}, ErrNotFound
}

const isoLayout = "2006-01-02T15:04:05"

// ago formats a log timestamp d before now, so fixtures stay inside the
// recency window whatever day the tests run.
func ago(d time.Duration, layout string) string { return testNow().Add(-d).Format(layout) }

// testNow is the clock of testEnv. Shift it to check no test depends on
// the day it runs.
var testNow = time.Now

func testEnv(t *testing.T, files map[string]string, run fakeRunner) *Env {
	return &Env{
		Runner: run, Files: fixtureRoot(t, files),
		Statfs: func(string) (FSStat, error) { return FSStat{}, os.ErrNotExist },
		Sleep:  func(context.Context, time.Duration) error { return nil },
		Now:    testNow, CPUSample: time.Millisecond,
	}
}

func TestParseMountinfo(t *testing.T) {
	in := `22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw
30 22 0:26 / /data rw,nosuid - tmpfs tmpfs rw,size=32768k
31 22 7:0 / /snap/core/1 ro,nodev shared:5 - squashfs /dev/loop0 ro
32 22 8:2 / /mnt/my\040disk rw - ext4 /dev/sda2 rw`
	ms := parseMountinfo([]byte(in))
	if len(ms) != 4 {
		t.Fatalf("got %d mounts", len(ms))
	}
	if ms[1].mountpoint != "/data" || ms[1].fstype != "tmpfs" || ms[1].dev != "0:26" {
		t.Errorf("bad /data mount: %+v", ms[1])
	}
	if !ms[2].readOnly {
		t.Error("snap mount should be read-only")
	}
	if ms[3].mountpoint != "/mnt/my disk" {
		t.Errorf("octal escape not decoded: %q", ms[3].mountpoint)
	}
}

func TestFilesystemsCollector(t *testing.T) {
	env := testEnv(t, map[string]string{"/proc/self/mountinfo": `22 1 8:1 / / rw - ext4 /dev/sda1 rw
30 22 0:26 / /data rw - tmpfs tmpfs rw
31 22 7:0 / /snap/x ro - squashfs /dev/loop0 ro
33 22 8:1 /var/lib/docker /etc/hosts rw - ext4 /dev/sda1 rw`}, nil)
	env.Statfs = func(p string) (FSStat, error) {
		switch p {
		case "/":
			return FSStat{Blocks: 1000, Bfree: 600, Bavail: 550, Bsize: 4096, Files: 100, Ffree: 90}, nil
		case "/data":
			return FSStat{Blocks: 8192, Bfree: 0, Bavail: 0, Bsize: 4096, Files: 10, Ffree: 9}, nil
		}
		t.Errorf("statfs called for %s (squashfs or duplicate device)", p)
		return FSStat{}, os.ErrNotExist
	}
	f := collectFilesystems(context.Background(), env)
	if len(f.Records) != 2 {
		t.Fatalf("got %d records: %+v", len(f.Records), f.Records)
	}
	d := f.Records[1].Fields
	if d["mount"] != "/data" || d["use_pct"] != 100 || d["size_h"] != "32M" {
		t.Errorf("unexpected /data record: %v", d)
	}
	if !strings.Contains(f.Records[1].Evidence[0].Excerpt, "100%") {
		t.Error("evidence should show 100%")
	}
}

func TestParseProcStat(t *testing.T) {
	s := "1234 (my (weird) proc) R 1 1234 1234 0 -1 4194560 100 0 0 0 250 50 0 0 20 0 1 0 5000 10000000 2560 18446744073709551615"
	ps, err := parseProcStat(s)
	if err != nil {
		t.Fatal(err)
	}
	if ps.pid != 1234 || ps.comm != "my (weird) proc" || ps.ticks != 300 || ps.startTicks != 5000 || ps.rssPages != 2560 {
		t.Fatalf("bad parse: %+v", ps)
	}
	if got := cpuPct(100, 1.0); got != 100 {
		t.Errorf("cpuPct(100 ticks, 1s) = %v, want 100", got)
	}
}

func TestOOMFromKernelLogAndCgroup(t *testing.T) {
	klog := `2026-12-09T10:00:00+0000 host kernel: nginx invoked oom-killer: gfp_mask=0x140cca
2026-12-09T10:00:00+0000 host kernel: Out of memory: Killed process 4242 (java) total-vm:9000000kB
2026-12-09T11:00:00+0000 host kernel: Memory cgroup out of memory: Killed process 4300 (java) total-vm:9000000kB`
	env := testEnv(t, map[string]string{
		"/sys/fs/cgroup/cgroup.controllers":                            "memory",
		"/sys/fs/cgroup/system.slice/app.service/memory.events.local":  "low 0\nhigh 0\nmax 9\noom 2\noom_kill 2\n",
		"/sys/fs/cgroup/system.slice/app.service/memory.max":           "536870912\n",
		"/sys/fs/cgroup/system.slice/fine.service/memory.events.local": "oom 0\noom_kill 0\n",
	}, fakeRunner{"journalctl -k -b --no-pager -o short-iso -n 5000": {Stdout: klog}})
	f := collectOOMKills(context.Background(), env)
	if len(f.Records) != 2 {
		t.Fatalf("got %d records: %+v", len(f.Records), f.Records)
	}
	k := f.Records[0].Fields
	if k["process"] != "java" || k["count"] != 2 || k["pid"] != "4300" {
		t.Errorf("kernel record: %v", k)
	}
	c := f.Records[1].Fields
	if c["unit"] != "app.service" || c["count"] != uint64(2) || c["memory_limit"] != "512M" {
		t.Errorf("cgroup record: %v", c)
	}
}

func TestOOMNoSourcesIsUnavailable(t *testing.T) {
	env := testEnv(t, map[string]string{}, fakeRunner{})
	if f := collectOOMKills(context.Background(), env); f.Status != StatusUnavailable {
		t.Fatalf("status = %s (%s)", f.Status, f.Note)
	}
}

func TestSystemdFailed(t *testing.T) {
	env := testEnv(t, nil, fakeRunner{
		"systemctl list-units --type=service --state=failed --no-legend --plain --no-pager": {
			Stdout: "backup.service loaded failed failed Nightly backup\n",
		},
		"journalctl -u backup.service -b --no-pager -o short-iso -n 15": {
			Stdout: "2026-12-09T03:00:00 host backup.sh[1]: rsync: connection refused\n2026-12-09T03:00:01 host systemd[1]: backup.service: Failed with result 'exit-code'.\n",
		},
	})
	f := collectSystemdFailed(context.Background(), env)
	if len(f.Records) != 1 || f.Records[0].Fields["unit"] != "backup.service" || len(f.Records[0].Evidence) != 2 {
		t.Fatalf("unexpected: %+v", f.Records)
	}
	// The unit's own error, not systemd's "Failed with result" after it.
	if ll := f.Records[0].Fields["last_log"].(string); !strings.Contains(ll, "rsync: connection refused") {
		t.Errorf("last_log should be the unit's own last line, got %q", ll)
	}
}

func TestUnitLastLog(t *testing.T) {
	if got := unitLastLog([]string{"h systemd[1]: Starting x...", "h systemd[1]: Failed to start x."}); got != "h systemd[1]: Failed to start x." {
		t.Errorf("only systemd lines: %q", got)
	}
	if got := unitLastLog(nil); got != "" {
		t.Errorf("no lines: %q", got)
	}
}

// TestSystemdNoBusAsNonRoot: systemd is PID 1 but a non-root systemctl
// finds no D-Bus system bus. That is not "systemd is not running": the
// report says failed units could not be checked.
func TestSystemdNoBusAsNonRoot(t *testing.T) {
	env := testEnv(t, map[string]string{"/proc/1/comm": "systemd\n"}, fakeRunner{
		"systemctl list-units --type=service --state=failed --no-legend --plain --no-pager": {ExitCode: 1, Stderr: "Failed to connect to bus: No such file or directory\n"},
	})
	env.Vis = NewVisibility()
	f := collectSystemdFailed(context.Background(), env)
	if f.Status != StatusUnavailable || !strings.Contains(f.Note, "systemd is running") {
		t.Errorf("status %s note %q", f.Status, f.Note)
	}
	if _, limits := env.Vis.Snapshot(); !strings.Contains(strings.Join(limits, "\n"), "failed units were not checked") {
		t.Errorf("limits: %v", limits)
	}
	// Without systemd as PID 1 the same error means no systemd.
	env = testEnv(t, nil, fakeRunner{
		"systemctl list-units --type=service --state=failed --no-legend --plain --no-pager": {ExitCode: 1, Stderr: "Failed to connect to bus: No such file or directory\n"},
	})
	if f := collectSystemdFailed(context.Background(), env); f.Note != "systemd is not running" {
		t.Errorf("note %q", f.Note)
	}
}

func TestSystemdAbsentIsUnavailable(t *testing.T) {
	env := testEnv(t, nil, fakeRunner{})
	if f := collectSystemdFailed(context.Background(), env); f.Status != StatusUnavailable {
		t.Fatalf("status = %s", f.Status)
	}
}

func TestServicesNginxDown(t *testing.T) {
	env := testEnv(t, map[string]string{
		"/usr/sbin/nginx":          "ELF",
		"/proc/1/comm":             "sleep\n",
		"/var/log/nginx/error.log": "2026/12/09 [notice] 1#1: start\n2026/12/09 20:09:15 [emerg] 8#8: unknown directive \"locaton\" in /etc/nginx/conf.d/shop.conf:4\n",
	}, fakeRunner{})
	f := collectServices(context.Background(), env)
	if len(f.Records) != 1 {
		t.Fatalf("got %d records", len(f.Records))
	}
	r := f.Records[0].Fields
	if r["name"] != "nginx" || r["running"] != false || r["expected_running"] != true {
		t.Errorf("record: %v", r)
	}
	if !strings.Contains(r["last_error"].(string), "locaton") {
		t.Errorf("last_error = %q", r["last_error"])
	}
}

func TestServicesDisabledUnitNotExpected(t *testing.T) {
	env := testEnv(t, map[string]string{"/usr/sbin/nginx": "ELF", "/proc/1/comm": "systemd\n"},
		fakeRunner{"systemctl is-enabled nginx.service": {Stdout: "disabled\n", ExitCode: 1}})
	f := collectServices(context.Background(), env)
	if f.Records[0].Fields["expected_running"] != false {
		t.Fatal("a disabled unit should not be expected to run")
	}
}

func TestServicesIgnoreUnitFilesWithoutSystemd(t *testing.T) {
	// RHEL containers ship systemctl, which reads unit files offline and says
	// "disabled", but systemd is not the init, so it manages nothing: the
	// answer is the traces the service left, here a log written just now.
	env := testEnv(t, map[string]string{"/usr/sbin/nginx": "ELF", "/proc/1/comm": "sh\n", "/var/log/nginx/access.log": "GET /\n"},
		fakeRunner{"systemctl is-enabled nginx.service": {Stdout: "disabled\n", ExitCode: 1}})
	f := collectServices(context.Background(), env)
	if f.Records[0].Fields["expected_running"] != true {
		t.Fatal("without systemd as init, a service that logged today is expected to run")
	}
}

// TestServicesWithoutSystemdNeedIntent: without systemd, an installed
// service is expected to run only on evidence it was meant to: enabled in
// another init, a pid file since init started, recent log activity or
// errors. An apache disabled weeks ago, whose last log is its old errors,
// is not (blind-v2 healthy-apache-disabled).
func TestServicesWithoutSystemdNeedIntent(t *testing.T) {
	old := testNow().Add(-21 * 24 * time.Hour)
	apacheErr := "[" + old.Format("Mon Jan 02 15:04:05.000000 2006") + "] [core:error] [pid 811:tid 811] (98)Address already in use: AH00072: make_sock: could not bind to address 0.0.0.0:80\n"
	base := func() map[string]string {
		return map[string]string{"/usr/sbin/apache2": "ELF", "/proc/1/comm": "sleep\n", "/var/log/apache2/error.log": apacheErr, "/var/log/apache2/access.log": ""}
	}
	for _, tc := range []struct {
		name  string
		extra map[string]string
		age   time.Duration // of error.log
		links []string      // symlinks to create
		want  bool
		why   string
	}{
		{"old errors, disabled", nil, 21 * 24 * time.Hour, []string{"/etc/rc2.d/K01apache2"}, false, "stopped on purpose"},
		{"enabled in sysv", nil, 21 * 24 * time.Hour, []string{"/etc/rc3.d/S01apache2"}, true, "/etc/rc3.d/S01apache2"},
		{"enabled in openrc", nil, 21 * 24 * time.Hour, []string{"/etc/runlevels/default/apache2"}, true, "/etc/runlevels/default/apache2"},
		{"fresh pid file", map[string]string{"/run/apache2/apache2.pid": "811\n"}, 21 * 24 * time.Hour, nil, true, "pid file /run/apache2/apache2.pid"},
		{"log written today", nil, time.Hour, nil, true, "/var/log/apache2/error.log written"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := base()
			for k, v := range tc.extra {
				files[k] = v
			}
			env := testEnv(t, files, fakeRunner{})
			at := testNow().Add(-tc.age)
			if err := os.Chtimes(env.Files.Root+"/var/log/apache2/error.log", at, at); err != nil {
				t.Fatal(err)
			}
			for _, l := range tc.links {
				symlink(t, env.Files, l, "../init.d/apache2")
			}
			r := collectServices(context.Background(), env).Records[0]
			if r.Fields["expected_running"] != tc.want {
				t.Fatalf("expected_running = %v, want %v: %+v", r.Fields["expected_running"], tc.want, r)
			}
			last := r.Evidence[len(r.Evidence)-1]
			if !strings.Contains(last.Excerpt, tc.why) {
				t.Errorf("evidence %q lacks %q", last.Excerpt, tc.why)
			}
		})
	}
}

func TestCertsFromNginxConfig(t *testing.T) {
	certPEM := selfSigned(t, "shop.example.test", testNow().Add(72*time.Hour))
	env := testEnv(t, map[string]string{
		"/etc/nginx/conf.d/shop.conf": "server {\n  ssl_certificate /etc/ssl/shop/fullchain.pem;\n  ssl_certificate_key /etc/ssl/shop/privkey.pem;\n}\n",
		"/etc/ssl/shop/fullchain.pem": certPEM,
		"/etc/ssl/shop/privkey.pem":   "-----BEGIN PRIVATE KEY-----\nnope\n-----END PRIVATE KEY-----\n",
	}, nil)
	f := collectCerts(context.Background(), env)
	if len(f.Records) != 1 {
		t.Fatalf("got %d records (note %q)", len(f.Records), f.Note)
	}
	r := f.Records[0].Fields
	if r["names"] != "shop.example.test" || r["days_left"] != 3 || r["path"] != "/etc/ssl/shop/fullchain.pem" {
		t.Errorf("record: %v", r)
	}
}

// TestCertDaysMatchEvidence: a certificate 2.99 days from expiry was
// headlined "expires in 2 days" while its evidence said "3.0 days from now".
func TestCertDaysMatchEvidence(t *testing.T) {
	for _, c := range []struct {
		left time.Duration
		days int
		ev   string
	}{
		{71*time.Hour + 50*time.Minute, 3, "(3.0 days from now)"},
		{61 * time.Hour, 3, "(2.5 days from now)"},
		{59 * time.Hour, 2, "(2.5 days from now)"},
		{10 * time.Hour, 0, "(0.4 days from now)"},
	} {
		env := testEnv(t, map[string]string{
			"/etc/nginx/conf.d/shop.conf": "server {\n  ssl_certificate /etc/ssl/shop/fullchain.pem;\n}\n",
			"/etc/ssl/shop/fullchain.pem": selfSigned(t, "shop.example.test", testNow().Add(c.left)),
		}, nil)
		f := collectCerts(context.Background(), env)
		if len(f.Records) != 1 {
			t.Fatalf("%v: got %d records (note %q)", c.left, len(f.Records), f.Note)
		}
		rec := f.Records[0]
		if rec.Fields["days_left"] != c.days || !strings.Contains(rec.Evidence[0].Excerpt, c.ev) {
			t.Errorf("%v: days_left %v, evidence %q; want %d and %s", c.left, rec.Fields["days_left"], rec.Evidence[0].Excerpt, c.days, c.ev)
		}
	}
}

func selfSigned(t *testing.T, cn string, notAfter time.Time) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn}, DNSNames: []string{cn},
		NotBefore: testNow().Add(-time.Hour), NotAfter: notAfter,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestRunAllRecoversPanics(t *testing.T) {
	facts := RunAll(context.Background(), &Env{}, []Collector{
		{"boom", func(context.Context, *Env) *Fact { panic("kaboom") }},
	})
	if facts["boom"].Status != StatusError {
		t.Fatalf("panic should become an error fact, got %+v", facts["boom"])
	}
}

// TestLoadUsesHostCPUs: the load average is host-wide, so it is divided by
// the host's online CPUs (/proc/stat), not by onduty's own CPU affinity.
func TestLoadUsesHostCPUs(t *testing.T) {
	stat := "cpu  1 2 3 4\n"
	for i := 0; i < 32; i++ {
		stat += "cpu" + itoa(i) + " 1 2 3 4\n"
	}
	env := testEnv(t, map[string]string{"/proc/loadavg": "8.00 8.00 8.00 2/300 999\n", "/proc/stat": stat + "intr 1\nctxt 2\n"}, nil)
	r := collectLoad(context.Background(), env).Records[0].Fields
	if r["ncpu"] != 32 || r["load1_per_cpu"] != 0.3 {
		t.Fatalf("record: %v", r)
	}
}

// TestServicesSystemdDaemonErrorWins: on a systemd host the unit journal
// ends with systemd's own "Failed with result" / "Failed to start" lines,
// after nginx's [emerg]. The [emerg] says why; it must be last_error.
func TestServicesSystemdDaemonErrorWins(t *testing.T) {
	journal := `2026-12-10T10:00:00+0000 web1 systemd[1]: Starting nginx.service - A high performance web server and a reverse proxy server...
2026-12-10T10:00:00+0000 web1 nginx[812]: 2026/12/10 10:00:00 [emerg] 812#812: unknown directive "locaton" in /etc/nginx/sites-enabled/default:24
2026-12-10T10:00:00+0000 web1 nginx[812]: nginx: configuration file /etc/nginx/nginx.conf test failed
2026-12-10T10:00:00+0000 web1 systemd[1]: nginx.service: Control process exited, code=exited, status=1/FAILURE
2026-12-10T10:00:00+0000 web1 systemd[1]: nginx.service: Failed with result 'exit-code'.
2026-12-10T10:00:00+0000 web1 systemd[1]: Failed to start nginx.service - A high performance web server and a reverse proxy server.
`
	run := fakeRunner{
		"systemctl is-enabled nginx.service":                           {Stdout: "enabled\n"},
		"journalctl -u nginx.service -b --no-pager -o short-iso -n 20": {Stdout: journal},
	}
	env := testEnv(t, map[string]string{"/usr/sbin/nginx": "ELF", "/proc/1/comm": "systemd\n"}, run)
	r := collectServices(context.Background(), env).Records[0].Fields
	if !strings.Contains(r["last_error"].(string), `unknown directive "locaton"`) {
		t.Errorf("last_error = %q", r["last_error"])
	}
	// With no daemon error at all, systemd's line is still better than nothing.
	run["journalctl -u nginx.service -b --no-pager -o short-iso -n 20"] = Result{Stdout: "2026-12-10T10:00:00+0000 web1 systemd[1]: nginx.service: Failed with result 'timeout'.\n"}
	r = collectServices(context.Background(), testEnv(t, map[string]string{"/usr/sbin/nginx": "ELF", "/proc/1/comm": "systemd\n"}, run)).Records[0].Fields
	if !strings.Contains(r["last_error"].(string), "Failed with result 'timeout'") {
		t.Errorf("fallback last_error = %q", r["last_error"])
	}
}

// TestOOMOldKernelFormat: kernels before 5.0 (CentOS/CloudLinux 7, Ubuntu
// 18.04) log "Kill process ... or sacrifice child" then "Killed process";
// each kill is counted once, and a memory cgroup kill is recognised.
func TestOOMOldKernelFormat(t *testing.T) {
	log := `[Thu Dec 10 10:00:00 2026] java invoked oom-killer: gfp_mask=0x14200ca, order=0, oom_score_adj=0
[Thu Dec 10 10:00:00 2026] Out of memory: Kill process 4300 (java) score 912 or sacrifice child
[Thu Dec 10 10:00:00 2026] Killed process 4300 (java) total-vm:4194304kB, anon-rss:3145728kB, file-rss:0kB, shmem-rss:0kB
[Thu Dec 10 10:05:00 2026] Memory cgroup out of memory: Kill process 77 (php-fpm) score 1000 or sacrifice child
[Thu Dec 10 10:05:00 2026] Killed process 77 (php-fpm) total-vm:524288kB, anon-rss:262144kB, file-rss:0kB
[Thu Dec 10 10:06:00 2026] Out of memory: Killed process 4400 (java) total-vm:4194304kB, anon-rss:3145728kB
`
	ev := parseOOMLines(log)
	if len(ev) != 3 {
		t.Fatalf("events: %+v", ev)
	}
	if ev[0].pid != "4300" || ev[0].process != "java" || ev[0].memcg {
		t.Errorf("old global kill: %+v", ev[0])
	}
	if ev[1].process != "php-fpm" || !ev[1].memcg {
		t.Errorf("old memcg kill: %+v", ev[1])
	}
	if ev[2].pid != "4400" || ev[2].memcg {
		t.Errorf("new-format kill: %+v", ev[2])
	}
}

// TestCertsUnreadableAreNotChecked: a certificate outside the read
// allow-list (/opt here) must be reported as not checked, not silently
// skipped while the fact says ok.
func TestCertsUnreadableAreNotChecked(t *testing.T) {
	env := testEnv(t, map[string]string{
		"/etc/nginx/conf.d/shop.conf": "server {\n  ssl_certificate /opt/bitnami/certs/server.crt;\n}\n",
	}, nil)
	env.Vis = NewVisibility()
	f := collectCerts(context.Background(), env)
	if f.Status != StatusUnavailable || !strings.Contains(f.Note, "/opt/bitnami/certs/server.crt") {
		t.Errorf("fact: %+v", f)
	}
	if _, limits := env.Vis.Snapshot(); len(limits) != 1 || !strings.Contains(limits[0], "1 certificate(s) not checked") {
		t.Errorf("limits: %v", limits)
	}
}
