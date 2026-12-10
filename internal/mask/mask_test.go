package mask

import (
	"strings"
	"testing"
)

func TestSecretsAreMasked(t *testing.T) {
	cases := []struct {
		name, in string
		secret   string // must not survive
	}{
		{"aws key id", "export AWS_ACCESS_KEY_ID=AKIAIOSFODNN7EXAMPLE", "AKIAIOSFODNN7EXAMPLE"},
		{"aws secret kv", "aws_secret_access_key = wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"},
		{"anthropic key", "ANTHROPIC_API_KEY=sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123", "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123"},
		{"openai key in text", "using key sk-proj-AbCdEfGhIjKlMnOpQrStUvWx for calls", "sk-proj-AbCdEfGhIjKlMnOpQrStUvWx"},
		{"github token", "token ghp_0123456789abcdefghijklmnopqrstuvwxyzAB", "ghp_0123456789abcdefghijklmnopqrstuvwxyzAB"},
		{"slack token", "SLACK=xoxb-123456789012-abcdefghijkl", "xoxb-123456789012-abcdefghijkl"},
		{"stripe", "stripe sk_live_4eC39HqLyjWDarjtT1zdp7dc", "sk_live_4eC39HqLyjWDarjtT1zdp7dc"},
		{"jwt", "cookie=eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0"},
		{"bearer header", "GET /api Authorization: Bearer abc123def456ghi789", "abc123def456ghi789"},
		{"password kv", "DB_PASSWORD=hunter2", "hunter2"},
		{"password yaml", "  password: \"s3cr3t value\"", "s3cr3t value"},
		{"password json", `{"db_password":"pa55word!"}`, "pa55word!"},
		{"query string", "GET /login?user=bob&passwd=letmein&x=1", "letmein"},
		{"client_secret", "client_secret=abcDEF123", "abcDEF123"},
		{"cli flag", "/usr/bin/app --password hunter22 --verbose", "hunter22"},
		{"cli token flag", "worker --token=t0k3nvalue", "t0k3nvalue"},
		{"secret-key flag", "minio server /data --secret-key S3CR3TKEY1", "S3CR3TKEY1"},
		{"access-key flag", "minio server --access-key AKEYVALUE9 --secret-key x", "AKEYVALUE9"},
		{"api_key flag", "exporter --api_key abcd1234efgh", "abcd1234efgh"},
		{"requirepass flag", "redis-server *:6379 --requirepass r3disPw", "r3disPw"},
		{"masterauth flag", "redis-server --masterauth m4sterPw", "m4sterPw"},
		{"db-password flag", "app --db-password hunter33", "hunter33"},
		{"client-secret flag", "oauth2-proxy --client-secret cl1entS3c", "cl1entS3c"},
		{"auth flag", "redis-cli -h cache --auth r3disAuth ping", "r3disAuth"},
		{"redis.conf requirepass", "bind 127.0.0.1\nrequirepass c0nfPw\nport 6379", "c0nfPw"},
		{"mysql -p", "mysqldump -u root -pS3cretPw shop > /backup/shop.sql", "S3cretPw"},
		{"url creds", "DATABASE_URL=postgres://app:Sup3rS3cret@db.internal:5432/app", "Sup3rS3cret"},
		{"redis url", "connecting to redis://:r3dispw@cache:6379", "r3dispw"},
		{"private key", "-----BEGIN RSA PRIVATE KEY-----\nMIIEpAIBAAKCAQEA7\nabc\n-----END RSA PRIVATE KEY-----", "MIIEpAIBAAKCAQEA7"},
		{"truncated private key", "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA", "b3BlbnNzaC1rZXktdjEAAAAA"},
	}
	for _, tc := range cases {
		m := New(Options{})
		out := m.Mask(tc.in)
		if strings.Contains(out, tc.secret) {
			t.Errorf("%s: secret survived: %q", tc.name, out)
		}
		if !strings.Contains(out, "<") {
			t.Errorf("%s: no placeholder in %q", tc.name, out)
		}
	}
}

func TestSecretsMaskedEvenWithOptionalCategoriesOff(t *testing.T) {
	out := New(Options{IPs: false, Emails: false}).Mask("password=x1y2z3 from 203.0.113.9 by ops@example.com")
	if strings.Contains(out, "x1y2z3") {
		t.Fatal("secrets must always be masked")
	}
	if !strings.Contains(out, "203.0.113.9") || !strings.Contains(out, "ops@example.com") {
		t.Fatalf("IPs/emails should be kept when disabled: %q", out)
	}
}

func TestIPsAndEmails(t *testing.T) {
	m := New(Options{IPs: true, Emails: true})
	in := "Failed password for root from 203.0.113.9 port 22; again from 203.0.113.9; admin Ops@Example.com, v6 2001:db8::1 and fe80::1ff:fe23:4567:890a%eth0"
	out := m.Mask(in)
	for _, leaked := range []string{"203.0.113.9", "Ops@Example.com", "2001:db8::1", "fe80::1ff:fe23:4567:890a"} {
		if strings.Contains(out, leaked) {
			t.Errorf("%s leaked: %q", leaked, out)
		}
	}
	if strings.Count(out, "<IP_1>") != 2 {
		t.Errorf("same IP should map to the same placeholder: %q", out)
	}
	if c := m.Counts(); c["IP"] != 3 || c["EMAIL"] != 1 {
		t.Errorf("counts = %v", c)
	}
}

func TestNoFalsePositives(t *testing.T) {
	// Operational text the LLM needs verbatim.
	keep := []string{
		"2026-12-09T20:08:48+00:00 vm01 kernel: Memory cgroup out of memory: Killed process 9084 (tail)",
		"Filesystem  Type  Size  Used  Avail  Use%\ntmpfs  tmpfs  32M  32M  0B  100%  /data",
		`2026/12/09 20:09:15 [emerg] 8#8: unknown directive "locaton" in /etc/nginx/conf.d/shop.conf:4`,
		"nginx listening on 127.0.0.1:8080 and 0.0.0.0:443",
		"listening on [::1]:6379 and [::]:80",
		"MAC 52:54:00:12:34:56 link up",
		"load average: 0.42 0.34 0.28",
		"ssl_certificate /etc/ssl/shop/fullchain.pem;",
		"PID USER %CPU RSS AGE COMMAND\n77 root 99.6 1M 5m /bin/sh /usr/local/bin/report-worker",
		"sshd[123]: Failed password for invalid user admin",
		"systemd[1]: backup.service: Failed with result 'exit-code'.",
		"kernel 6.1.0-18-amd64 version 999.1.2.3",
		"rsync --bypass-cache /data --passive-ftp host",
		"curl --compressed --author-mode x",
	}
	for _, s := range keep {
		if out := New(Options{IPs: true, Emails: true}).Mask(s); out != s {
			t.Errorf("changed text that holds no secret:\n in: %q\nout: %q", s, out)
		}
	}
}

func TestPlaceholdersAreStableAcrossCalls(t *testing.T) {
	m := New(Options{IPs: true})
	a, b := m.Mask("from 198.51.100.7"), m.Mask("to 198.51.100.7 and 198.51.100.8")
	if a != "from <IP_1>" || b != "to <IP_1> and <IP_2>" {
		t.Fatalf("got %q / %q", a, b)
	}
}

func TestIdempotent(t *testing.T) {
	m := New(Options{IPs: true, Emails: true})
	once := m.Mask("password=abc token: Bearer zzzzzzzzzzzz 10.1.2.3")
	if twice := m.Mask(once); twice != once {
		t.Fatalf("masking twice changed the text:\n%q\n%q", once, twice)
	}
}
