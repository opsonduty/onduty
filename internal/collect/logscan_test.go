package collect

import (
	"context"
	"testing"
)

// TestClientTextIsNotAnErrorSignature: text a remote client controls (access
// log User-Agent/Referer/URL, the request path nginx and apache quote in
// error-log lines) must not raise MySQL or clock findings. The same
// signature in an application's own log still counts.
func TestClientTextIsNotAnErrorSignature(t *testing.T) {
	ua := `203.0.113.9 - - [10/Dec/2026:10:00:00 +0000] "GET / HTTP/1.1" 200 612 "-" "Too many connections; System clock wrong by -86400 seconds"` + "\n"
	files := map[string]string{
		"/usr/sbin/mariadbd":                       "ELF",
		"/var/log/nginx/access.log":                ua,
		"/var/log/nginx/ssl_access.log":            ua,
		"/var/log/apache2/other_vhosts_access.log": "shop:443 " + ua,
		"/var/log/httpd/access_log":                ua,
		"/var/log/nginx/error.log":                 `2026/12/10 10:00:00 [error] 7#7: *1 open() "/var/www/html/Too many connections" failed (2: No such file or directory), client: 203.0.113.9, server: _, request: "GET /Too%20many%20connections HTTP/1.1"` + "\n",
		"/var/log/apache2/error.log":               `[Thu Dec 10 10:00:00 2026] [core:info] [pid 9] [client 203.0.113.9:5555] AH00128: File does not exist: /var/www/html/System clock wrong by 86400 seconds` + "\n",
		"/var/log/syslog":                          "Dec 10 10:00:00 web1 shop: started\n",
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
	files["/var/log/shop/app.log"] = "2026-12-10T10:00:01 shop: ERROR 1040 (HY000): Too many connections\n"
	if s := scanLogs(testEnv(t, files, nil), appLogs(testEnv(t, files, nil)), tooManyConnRe, 256<<10); s.count != 1 {
		t.Errorf("app log hit: got %d, want 1", s.count)
	}
	// Webroot opts in to request lines: they are its evidence.
	if s := scanRequestLogs(env, []string{"/var/log/nginx/error.log"}, tooManyConnRe, 256<<10); s.count != 1 {
		t.Errorf("scanRequestLogs should keep request lines, got %d", s.count)
	}
}
