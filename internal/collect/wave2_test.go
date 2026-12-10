package collect

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func writeFixture(t *testing.T, r *FileReader, p, body string) {
	t.Helper()
	full := filepath.Join(r.Root, p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func stat(pid, ppid int, comm, state string) string {
	// pid (comm) state ppid pgrp session tty tpgid flags minflt cminflt majflt cmajflt utime stime cutime cstime prio nice threads itreal starttime vsize rss
	return itoa(pid) + " (" + comm + ") " + state + " " + itoa(ppid) + " 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 100 0 0\n"
}

func TestZombies(t *testing.T) {
	files := map[string]string{
		"/proc/uptime":             "1000.0 0\n",
		"/proc/sys/kernel/pid_max": "100\n",
		"/proc/1/stat":             stat(1, 0, "systemd", "S"),
		"/proc/1/comm":             "systemd\n",
		"/proc/50/stat":            stat(50, 1, "queue-worker", "S"),
		"/proc/50/comm":            "queue-worker\n",
		"/proc/50/cmdline":         "/usr/local/bin/queue-worker\x00",
		"/proc/70/stat":            stat(70, 1, "bash", "S"),
	}
	for i := 0; i < 6; i++ {
		files["/proc/"+itoa(60+i)+"/stat"] = stat(60+i, 50, "job", "Z")
	}
	files["/proc/71/stat"] = stat(71, 70, "true", "Z")
	env := testEnv(t, files, nil)
	f := collectZombies(context.Background(), env)
	if len(f.Records) != 2 {
		t.Fatalf("records: %+v", f.Records)
	}
	r := f.Records[0].Fields
	if r["zombies"] != 6 || r["total_zombies"] != 7 || r["parent_comm"] != "queue-worker" || r["pid_pct"] != 7 || r["pid1_reaps_orphans"] != true {
		t.Errorf("record: %v", r)
	}
}

func TestParseProcLocks(t *testing.T) {
	ls := parseProcLocks([]byte("1: POSIX  ADVISORY  WRITE 1234 08:01:131090 0 EOF\n1: -> POSIX  ADVISORY  WRITE 1300 08:01:131090 0 EOF\n2: FLOCK  ADVISORY  WRITE 99 00:2e:77 0 EOF\n"))
	if len(ls) != 3 || ls[0].pid != 1234 || ls[0].ino != 131090 || ls[0].waiter || !ls[1].waiter || ls[1].pid != 1300 || ls[2].kind != "FLOCK" || ls[2].ino != 77 {
		t.Fatalf("%+v", ls)
	}
}

func TestPkgLockStuck(t *testing.T) {
	env := testEnv(t, map[string]string{
		"/var/lib/dpkg/lock-frontend": "",
		"/proc/uptime":                "100000.0 0\n",
		"/proc/300/stat":              stat(300, 1, "apt-get", "T"),
		"/proc/300/comm":              "apt-get\n",
		"/proc/300/cmdline":           "apt-get\x00-y\x00upgrade\x00",
		"/var/log/nightly-update.log": "E: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 300 (apt-get)\n",
	}, nil)
	info, err := os.Stat(filepath.Join(env.Files.Root, "/var/lib/dpkg/lock-frontend"))
	if err != nil {
		t.Fatal(err)
	}
	ino := info.Sys().(*syscall.Stat_t).Ino
	writeFixture(t, env.Files, "/proc/locks", "1: POSIX  ADVISORY  WRITE 300 08:01:"+itoa(int(ino))+" 0 EOF\n")
	f := collectPkgLocks(context.Background(), env)
	if len(f.Records) != 1 {
		t.Fatalf("records: %+v (%s)", f.Records, f.Note)
	}
	r := f.Records[0].Fields
	if r["holder_pid"] != 300 || r["holder_stopped"] != true || r["log_hits"] != 1 || r["blamed_pid"] != 300 || r["tool"] != "apt/dpkg" {
		t.Errorf("record: %v", r)
	}
}

func TestPkgLockFreeIsQuiet(t *testing.T) {
	env := testEnv(t, map[string]string{
		"/var/lib/dpkg/lock-frontend": "",
		"/proc/locks":                 "1: POSIX  ADVISORY  WRITE 300 08:01:1 0 EOF\n",
	}, nil)
	if f := collectPkgLocks(context.Background(), env); len(f.Records) != 0 {
		t.Fatalf("lock file not held: %+v", f.Records)
	}
}

func utmpRec(typ int16, user, line, host string, t time.Time) []byte {
	r := make([]byte, utmpSize)
	binary.LittleEndian.PutUint16(r[0:2], uint16(typ))
	copy(r[8:40], line)
	copy(r[44:76], user)
	copy(r[76:332], host)
	binary.LittleEndian.PutUint32(r[340:344], uint32(t.Unix()))
	return r
}

func TestFail2banBansAdmin(t *testing.T) {
	now := testNow()
	wtmp := string(utmpRec(7, "ops", "pts/0", "192.0.2.50", now.Add(-time.Hour))) + string(utmpRec(8, "", "pts/0", "", now))
	env := testEnv(t, map[string]string{
		"/var/log/auth.log": "Dec  9 10:00:00 web1 sshd[1]: Accepted publickey for deploy from 198.51.100.23 port 5555 ssh2\n" +
			"Dec  9 10:00:00 web1 sshd[2]: Failed password for root from 203.0.113.9 port 1 ssh2\n",
		"/var/log/fail2ban.log": "2026-12-10 09:00:00,000 fail2ban.filter [9]: INFO [sshd] Found 198.51.100.23 - 2026-12-10 09:00:00\n" +
			"2026-12-10 09:00:01,000 fail2ban.actions [9]: NOTICE  [sshd] Ban 198.51.100.23\n" +
			"2026-12-10 09:00:02,000 fail2ban.actions [9]: NOTICE  [sshd] Ban 203.0.113.9\n" +
			"2026-12-10 09:00:03,000 fail2ban.actions [9]: NOTICE  [sshd] Ban 192.0.2.50\n" +
			"2026-12-10 09:00:04,000 fail2ban.actions [9]: NOTICE  [sshd] Ban 192.0.2.77\n" +
			"2026-12-10 09:30:00,000 fail2ban.actions [9]: NOTICE  [sshd] Unban 192.0.2.77\n",
		"/var/log/wtmp": wtmp,
	}, nil)
	f := collectFail2ban(context.Background(), env)
	if len(f.Records) != 2 {
		t.Fatalf("records: %+v", f.Records)
	}
	got := map[string]map[string]any{}
	for _, r := range f.Records {
		got[r.Fields["ip"].(string)] = r.Fields
	}
	if r := got["198.51.100.23"]; r == nil || r["user"] != "deploy" || r["failures"] != 1 || r["jail"] != "sshd" {
		t.Errorf("admin: %v", r)
	}
	if r := got["192.0.2.50"]; r == nil || r["user"] != "ops" {
		t.Errorf("wtmp login: %v", r)
	}
}

func TestCronInterval(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"@daily": 24 * time.Hour, "*/5 * * * *": 5 * time.Minute, "15 * * * *": time.Hour,
		"15 1 * * *": 24 * time.Hour, "0 3 * * 0": 7 * 24 * time.Hour, "0 3 1 * *": 31 * 24 * time.Hour,
		"0 */6 * * *": 6 * time.Hour, "0 1,13 * * *": 12 * time.Hour,
		// Day restrictions: the longest gap between runs, not the hourly step.
		"0 * * * 1-5": 3 * 24 * time.Hour, "0 */2 * * mon-fri": 3 * 24 * time.Hour,
		"30 * * * 1,3,5": 3 * 24 * time.Hour, "0 * * * 0,6": 6 * 24 * time.Hour,
		"0 9 * * 1-7": 24 * time.Hour, "*/15 * * * 0-6/2": 2 * 24 * time.Hour,
		"0 * 1 * *": 31 * 24 * time.Hour, "0 * 1,15 * 1": 7 * 24 * time.Hour,
		"0 * * 1 *": 366 * 24 * time.Hour,
	} {
		if got := cronInterval(in); got != want {
			t.Errorf("%q: got %v want %v", in, got, want)
		}
	}
}

func TestCronSilentFailure(t *testing.T) {
	env := testEnv(t, map[string]string{
		"/proc/5/comm":              "cron\n",
		"/etc/debian_version":       "12\n",
		"/etc/cron.d/report":        "MAILTO=ops@example.com\n15 1 * * * root /usr/local/bin/report.sh >> /var/log/report.log 2>&1\n",
		"/etc/cron.d/gone":          "0 2 * * * root /usr/local/bin/missing.sh\n",
		"/etc/cron.d/ok":            "0 2 * * * root /usr/local/bin/ok.sh > /dev/null 2>&1\n",
		"/usr/local/bin/report.sh":  "#!/bin/sh\n",
		"/usr/local/bin/ok.sh":      "#!/bin/sh\n",
		"/var/log/report.log":       "starting\nreport.sh: 3: psql: not found\nERROR: report query failed\n",
		"/var/log/mail.log":         "postfix/smtp[1]: ABC: to=<ops@example.com>, relay=none, status=bounced (Host not found)\n",
		"/etc/cron.daily/backup.sh": "#!/bin/sh\n",
		"/etc/cron.daily/logrotate": "#!/bin/sh\n",
	}, nil)
	for _, p := range []string{"/usr/local/bin/report.sh", "/usr/local/bin/ok.sh", "/etc/cron.daily/backup.sh", "/etc/cron.daily/logrotate"} {
		if err := os.Chmod(filepath.Join(env.Files.Root, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f := collectCron(context.Background(), env)
	by := map[string]map[string]any{}
	for _, r := range f.Records {
		by[r.Fields["job"].(string)] = r.Fields
	}
	if len(f.Records) != 3 {
		t.Fatalf("records: %v", by)
	}
	r := by["15 1 * * * /usr/local/bin/report.sh >> /var/log/report.log 2>&1"]
	if r == nil || r["log_errors"] != 2 || r["mail_bounces"] != 1 || r["output"] != "/var/log/report.log" {
		t.Errorf("report job: %v", r)
	}
	if r := by["0 2 * * * /usr/local/bin/missing.sh"]; r == nil || r["command_missing"] != true {
		t.Errorf("missing job: %v", r)
	}
	if r := by["/etc/cron.daily/backup.sh"]; r == nil || !strings.Contains(r["skip_reason"].(string), "name") {
		t.Errorf("run-parts: %v", r)
	}
}

// TestCronWeekdayJobNotStaleOnMonday: an hourly weekday job last wrote its
// log Friday night; on Monday morning that is normal, not a stale job.
func TestCronWeekdayJobNotStaleOnMonday(t *testing.T) {
	mon := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	files := map[string]string{
		"/proc/5/comm":           "cron\n",
		"/etc/cron.d/sync":       "0 * * * 1-5 root /usr/local/bin/sync.sh >> /var/log/sync.log 2>&1\n",
		"/usr/local/bin/sync.sh": "#!/bin/sh\n",
		"/var/log/sync.log":      "synced\n",
	}
	env := testEnv(t, files, nil)
	env.Now = func() time.Time { return mon }
	_ = os.Chmod(filepath.Join(env.Files.Root, "/usr/local/bin/sync.sh"), 0o755)
	fri := time.Date(2026, 12, 11, 23, 0, 0, 0, time.Local)
	_ = os.Chtimes(filepath.Join(env.Files.Root, "/var/log/sync.log"), fri, fri)
	_ = os.Chtimes(filepath.Join(env.Files.Root, "/etc/cron.d/sync"), fri.AddDate(0, -1, 0), fri.AddDate(0, -1, 0))
	for _, r := range collectCron(context.Background(), env).Records {
		if r.Fields["stale"] == true {
			t.Errorf("weekday job stale on Monday: %v", r.Fields)
		}
	}
	// A week without output is still stale.
	env.Now = func() time.Time { return fri.AddDate(0, 0, 10) }
	stale := false
	for _, r := range collectCron(context.Background(), env).Records {
		stale = stale || r.Fields["stale"] == true
	}
	if !stale {
		t.Error("10 days without output should be stale")
	}
}

// TestCronUnreadableIsNotMissing: as non-root, a job under /root cannot be
// stat'ed. That is unknown, not "command missing" or "never written".
func TestCronUnreadableIsNotMissing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can stat anything")
	}
	env := testEnv(t, map[string]string{
		"/proc/5/comm":        "cron\n",
		"/etc/crontab":        "0 2 * * * root /root/backup.sh > /root/backup.log 2>&1\n",
		"/root/backup.sh":     "#!/bin/sh\n",
		"/root/backup.log":    "ok\n",
		"/etc/debian_version": "12\n",
	}, nil)
	env.Vis = NewVisibility()
	env.Files.Vis = env.Vis
	old := time.Now().AddDate(0, -1, 0)
	_ = os.Chtimes(filepath.Join(env.Files.Root, "/etc/crontab"), old, old)
	root := filepath.Join(env.Files.Root, "root")
	if err := os.Chmod(root, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	// No problem found, so no record: the job is not reported at all.
	if f := collectCron(context.Background(), env); len(f.Records) != 0 {
		t.Errorf("unreadable job reported as a problem: %+v", f.Records)
	}
	if _, limits := env.Vis.Snapshot(); len(limits) != 1 || !strings.Contains(limits[0], "/root/backup.sh") {
		t.Errorf("limits: %v", limits)
	}
}

func TestWebrootPermissions(t *testing.T) {
	env := testEnv(t, map[string]string{
		"/etc/debian_version":         "12\n",
		"/etc/nginx/nginx.conf":       "user www-data;\nhttp { include /etc/nginx/conf.d/*.conf; }\n",
		"/etc/nginx/conf.d/shop.conf": "server {\n  listen 80;\n  root /var/www/shop;\n  # root /var/www/old;\n}\n",
		"/etc/passwd":                 "root:x:0:0::/root:/bin/sh\nwww-data:x:33:33::/var/www:/usr/sbin/nologin\n",
		"/etc/group":                  "root:x:0:\nwww-data:x:33:\n",
		"/var/www/shop/index.html":    "<h1>shop</h1>",
		"/var/log/nginx/error.log":    ago(time.Hour, "2006/01/02 15:04:05") + ` [error] 9#9: *1 open() "/var/www/shop/index.html" failed (13: Permission denied), client: 127.0.0.1` + "\n",
		"/var/log/nginx/access.log":   `127.0.0.1 - - [10/Dec/2026:10:00:00 +0000] "GET / HTTP/1.1" 403 153 "-" "curl"` + "\n",
	}, nil)
	// The fixture files are owned by the test user, not www-data: mode 700
	// on the docroot denies www-data (others get nothing).
	if err := os.Chmod(env.Files.Root, 0o755); err != nil { // t.TempDir is 0700
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(env.Files.Root, "/var/www/shop"), 0o700); err != nil {
		t.Fatal(err)
	}
	f := collectWebroot(context.Background(), env)
	if len(f.Records) != 1 {
		t.Fatalf("records: %+v", f.Records)
	}
	r := f.Records[0].Fields
	if r["docroot"] != "/var/www/shop" || r["web_user"] != "www-data" || r["readable"] != false || r["perm_errors"] != 1 || r["http_403"] != 1 {
		t.Errorf("record: %v", r)
	}
	if !strings.Contains(r["blocker"].(string), "/var/www/shop") {
		t.Errorf("blocker: %v", r["blocker"])
	}
}

func TestTimeSync(t *testing.T) {
	tracking := "Reference ID    : 00000000 ()\nStratum         : 0\nSystem time     : 0.000000000 seconds slow of NTP time\nLeap status     : Not synchronised\n"
	env := testEnv(t, map[string]string{
		"/proc/9/comm":      "chronyd\n",
		"/var/log/app.log":  ago(time.Hour, "2006-01-02 15:04:05") + " sync: x509: certificate has expired or is not yet valid: current time 2026-01-01T00:00:00Z is before 2026-03-01T00:00:00Z\n",
		"/var/log/messages": ago(time.Hour, time.Stamp) + " web1 chronyd[9]: System clock wrong by 3600.5 seconds\n",
	}, fakeRunner{"chronyc -n tracking": {Stdout: tracking}})
	f := collectTimeSync(context.Background(), env)
	r := f.Records[0].Fields
	if r["daemon"] != "chronyd" || r["synced"] != "no" || r["unsynced"] != true || r["symptom_hits"] != 1 || r["clock_log_hits"] != 1 {
		t.Errorf("record: %v", r)
	}
	// chronyc's 0s offset is what it measured: it wins over the log.
	if r["offset_abs_s"] != 0.0 {
		t.Errorf("offset: %v", r["offset_abs_s"])
	}

	env = testEnv(t, map[string]string{"/var/log/messages": ago(time.Hour, time.Stamp) + " web1 chronyd[9]: System clock wrong by 3600.5 seconds\n"}, nil)
	r = collectTimeSync(context.Background(), env).Records[0].Fields
	if r["offset_s"] != -3600.5 || !strings.Contains(r["offset_text"].(string), "behind") {
		t.Errorf("offset from log: %v %v", r["offset_s"], r["offset_text"])
	}
	env = testEnv(t, map[string]string{"/var/log/app.log": "all good\n"}, nil)
	r = collectTimeSync(context.Background(), env).Records[0].Fields
	if r["unsynced"] != false || r["symptom_hits"] != 0 || r["offset_s"] != nil {
		t.Errorf("healthy: %v", r)
	}
}

// TestWebrootBotNoiseIsNotCritical: "directory index ... is forbidden" only
// means autoindex is off, and scanners probing a protected .env or one
// private file get "Permission denied": none of it means the site cannot be
// served. The docroot index denied still does.
func TestWebrootBotNoiseIsNotCritical(t *testing.T) {
	ts := ago(time.Hour, "2006/01/02 15:04:05")
	noise := ts + ` [error] 9#9: *1 directory index of "/var/www/shop/images/" is forbidden, client: 198.51.100.4, server: _, request: "GET /images/ HTTP/1.1"` + "\n" +
		ts + ` [error] 9#9: *2 open() "/var/www/shop/.env" failed (13: Permission denied), client: 198.51.100.4, server: _, request: "GET /.env HTTP/1.1"` + "\n" +
		ts + ` [error] 9#9: *3 open() "/var/www/shop/.git/config" failed (13: Permission denied), client: 198.51.100.4, server: _, request: "GET /.git/config HTTP/1.1"` + "\n" +
		ts + ` [error] 9#9: *4 open() "/var/www/shop/private/report.pdf" failed (13: Permission denied), client: 198.51.100.4, server: _, request: "GET /private/report.pdf HTTP/1.1"` + "\n"
	files := map[string]string{
		"/etc/debian_version":         "12\n",
		"/etc/nginx/nginx.conf":       "user www-data;\nhttp { include /etc/nginx/conf.d/*.conf; }\n",
		"/etc/nginx/conf.d/shop.conf": "server {\n  listen 80;\n  root /var/www/shop;\n}\n",
		"/etc/passwd":                 "root:x:0:0::/root:/bin/sh\nwww-data:x:33:33::/var/www:/usr/sbin/nologin\n",
		"/etc/group":                  "root:x:0:\nwww-data:x:33:\n",
		"/var/www/shop/index.html":    "<h1>shop</h1>\n",
		"/var/log/nginx/error.log":    noise,
	}
	r := collectWebroot(context.Background(), testEnv(t, files, nil)).Records[0].Fields
	if r["perm_errors"] != 0 || r["perm_errors_isolated"] != 3 {
		t.Errorf("bot noise counted as a site permission problem: %v", r)
	}
	files["/var/log/nginx/error.log"] = noise + ts + ` [crit] 9#9: *5 open() "/var/www/shop/index.html" failed (13: Permission denied), client: 127.0.0.1, server: _, request: "GET / HTTP/1.1"` + "\n"
	if r := collectWebroot(context.Background(), testEnv(t, files, nil)).Records[0].Fields; r["perm_errors"] != 1 {
		t.Errorf("index denied must count: %v", r)
	}
	if h, _ := sitePermErrors(map[string]int{"/var/www/shop/a.css": 1, "/var/www/shop/b.js": 1, "/var/www/shop/img/c.png": 2, "/var/www/shop/.env": 5}, "/var/www/shop"); h != 4 {
		t.Errorf("three different files denied is the site's problem: got %d, want 4", h)
	}
}
