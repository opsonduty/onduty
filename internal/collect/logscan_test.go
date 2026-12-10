package collect

import (
	"context"
	"testing"
	"time"
)

// TestClientTextIsNotAnErrorSignature: text a remote client controls (access
// log User-Agent/Referer/URL, the request path nginx and apache quote in
// error-log lines) must not raise MySQL or clock findings. The same
// signature in an application's own log still counts.
func TestClientTextIsNotAnErrorSignature(t *testing.T) {
	ua := `203.0.113.9 - - [` + ago(time.Hour, "02/Jan/2006:15:04:05 -0700") + `] "GET / HTTP/1.1" 200 612 "-" "Too many connections; System clock wrong by -86400 seconds"` + "\n"
	files := map[string]string{
		"/usr/sbin/mariadbd":                       "ELF",
		"/var/log/nginx/access.log":                ua,
		"/var/log/nginx/ssl_access.log":            ua,
		"/var/log/apache2/other_vhosts_access.log": "shop:443 " + ua,
		"/var/log/httpd/access_log":                ua,
		"/var/log/nginx/error.log":                 ago(time.Hour, "2006/01/02 15:04:05") + ` [error] 7#7: *1 open() "/var/www/html/Too many connections" failed (2: No such file or directory), client: 203.0.113.9, server: _, request: "GET /Too%20many%20connections HTTP/1.1"` + "\n",
		"/var/log/apache2/error.log":               "[" + ago(time.Hour, "Mon Jan _2 15:04:05 2006") + `] [core:info] [pid 9] [client 203.0.113.9:5555] AH00128: File does not exist: /var/www/html/System clock wrong by 86400 seconds` + "\n",
		"/var/log/syslog":                          ago(time.Hour, time.Stamp) + " web1 shop: started\n",
	}
	env := testEnv(t, files, nil)
	for _, p := range appLogs(env) {
		if accessLogRe.MatchString(p) {
			t.Errorf("access log scanned for error signatures: %s", p)
		}
	}
	if s := scanLogs(env, appLogs(env), tooManyConnRe, 256<<10); s.count != 0 {
		t.Errorf("client text matched Too many connections: %+v", s.evidence)
	}
	if s := scanLogs(env, appLogs(env), clockLogRe, 256<<10); s.count != 0 {
		t.Errorf("client text matched a clock error: %+v", s.evidence)
	}
	f := collectMySQL(context.Background(), env)
	for _, r := range f.Records {
		if r.Fields["too_many_hits"] != 0 {
			t.Errorf("mysql too_many_hits from client text: %v", r.Fields)
		}
	}

	// The real thing, in the application's own log, is still found.
	files["/var/log/shop/app.log"] = ago(time.Hour, isoLayout) + " shop: ERROR 1040 (HY000): Too many connections\n"
	if s := scanLogs(testEnv(t, files, nil), appLogs(testEnv(t, files, nil)), tooManyConnRe, 256<<10); s.count != 1 {
		t.Errorf("app log hit: got %d, want 1", s.count)
	}
	// Webroot opts in to request lines: they are its evidence.
	if s := scanRequestLogs(env, []string{"/var/log/nginx/error.log"}, tooManyConnRe, 256<<10); s.count != 1 {
		t.Errorf("scanRequestLogs should keep request lines, got %d", s.count)
	}
}

func TestLogTime(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.Local)
	cases := []struct {
		line string
		want time.Time
	}{
		{"2026-12-09T08:01:02 shop: ERROR", time.Date(2026, 12, 9, 8, 1, 2, 0, time.Local)},
		{"2026-12-09 08:01:02,123 fail2ban", time.Date(2026, 12, 9, 8, 1, 2, 0, time.Local)},
		{"2026-12-09T08:01:02+0000 web1 chronyd[9]: x", time.Date(2026, 12, 9, 8, 1, 2, 0, time.UTC)},
		{"2026-12-09T08:01:02.5Z x", time.Date(2026, 12, 9, 8, 1, 2, 0, time.UTC)},
		{"2026/12/09 08:01:02 [error] 7#7: x", time.Date(2026, 12, 9, 8, 1, 2, 0, time.Local)},
		{"Dec  9 08:01:02 web1 x", time.Date(2026, 12, 9, 8, 1, 2, 0, time.Local)},
		{"Dec 31 23:00:00 web1 x", time.Date(2025, 12, 31, 23, 0, 0, 0, time.Local)}, // no year: last December
		{"[Wed Dec 09 08:01:02.123456 2026] [core:error] x", time.Date(2026, 12, 9, 8, 1, 2, 0, time.Local)},
		{"[09-Dec-2026 08:01:02] WARNING: [pool www]", time.Date(2026, 12, 9, 8, 1, 2, 0, time.Local)},
	}
	for _, c := range cases {
		got, ok := logTime(c.line, now)
		if !ok || !got.Equal(c.want) {
			t.Errorf("%q: got %v %v, want %v", c.line, got, ok, c.want)
		}
	}
	if _, ok := logTime("ERROR 1040 (HY000): Too many connections", now); ok {
		t.Error("a line without a timestamp has no time")
	}
}

// TestOldLogLinesDoNotFire: an error weeks old describes a problem that may
// long be fixed; it must not raise a finding today. Lines without a
// timestamp still count (nothing says they are old).
func TestOldLogLinesDoNotFire(t *testing.T) {
	old := 21 * 24 * time.Hour
	files := map[string]string{
		"/usr/sbin/mariadbd":       "ELF",
		"/var/log/shop/app.log":    ago(old, isoLayout) + " shop: ERROR 1040 (HY000): Too many connections\n" + ago(old, isoLayout) + " sync: certificate is not yet valid\n",
		"/var/log/messages":        ago(old, time.Stamp) + " web1 chronyd[9]: System clock wrong by 3600.5 seconds\n",
		"/var/log/nginx/error.log": ago(old, "2006/01/02 15:04:05") + ` [crit] 9#9: *1 open() "/var/www/html/index.html" failed (13: Permission denied), client: 127.0.0.1` + "\n",
	}
	env := testEnv(t, files, nil)
	for _, r := range collectMySQL(context.Background(), env).Records {
		if r.Fields["too_many_hits"] != 0 {
			t.Errorf("mysql fired on a 3-week-old line: %v", r.Fields)
		}
	}
	ts := collectTimeSync(context.Background(), env).Records[0].Fields
	if ts["clock_log_hits"] != 0 || ts["symptom_hits"] != 0 || ts["offset_s"] != nil {
		t.Errorf("time-drift fired on 3-week-old lines: %v", ts)
	}
	if s := scanRequestLogs(env, []string{"/var/log/nginx/error.log"}, webPermRe, 256<<10); s.count != 0 {
		t.Errorf("webroot counted a 3-week-old permission error")
	}
	files["/var/log/shop/app.log"] = "ERROR 1040 (HY000): Too many connections\n"
	if s := scanRecentLogs(testEnv(t, files, nil), []string{"/var/log/shop/app.log"}, tooManyConnRe, 256<<10); s.count != 1 {
		t.Error("an undated line must still count")
	}
}

// TestSyncedDaemonPastStepIsHistory: chronyd logs "System clock wrong by"
// when it steps the clock at boot; once it reports synchronised that is
// history, not a finding.
func TestSyncedDaemonPastStepIsHistory(t *testing.T) {
	tracking := "System time     : 0.000012 seconds fast of NTP time\nLeap status     : Normal\n"
	env := testEnv(t, map[string]string{
		"/proc/9/comm":      "chronyd\n",
		"/var/log/messages": ago(time.Hour, time.Stamp) + " web1 chronyd[9]: System clock wrong by 2.5 seconds, adjustment started\n",
	}, fakeRunner{"chronyc -n tracking": {Stdout: tracking}})
	r := collectTimeSync(context.Background(), env).Records[0].Fields
	if r["synced"] != "yes" || r["clock_log_hits"] != 0 || r["past_clock_log_hits"] != 1 || r["unsynced"] != false {
		t.Errorf("record: %v", r)
	}
}
