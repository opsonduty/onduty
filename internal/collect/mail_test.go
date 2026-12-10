package collect

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMailQueuePostfixDeferred(t *testing.T) {
	files := map[string]string{
		"/usr/sbin/postfix":                    "ELF",
		"/var/spool/postfix/deferred/A/A1B2C3": "x",
		"/var/spool/postfix/deferred/B/B1B2C3": "x",
		"/var/spool/postfix/active/C1":         "x",
	}
	var log strings.Builder
	for i := 0; i < 6; i++ {
		log.WriteString("Dec 10 10:00:00 mail postfix/smtp[9]: A1B2C3: to=<a@example.org>, relay=none, delay=1, dsn=4.4.1, status=deferred (connect to smtp.example.org[192.0.2.1]:25: Connection timed out)\n")
	}
	log.WriteString("Dec 10 10:00:01 mail postfix/smtp[9]: B1: to=<b@example.org>, relay=x, status=deferred (host x said: 421 try later)\n")
	files["/var/log/mail.log"] = log.String()
	f := collectMailQueue(context.Background(), testEnv(t, files, fakeRunner{}))
	if len(f.Records) != 1 {
		t.Fatalf("records: %+v", f.Records)
	}
	r := f.Records[0].Fields
	if r["queued"] != 3 || r["deferred"] != 2 || r["log_deferred"] != 7 || r["log_sent"] != 0 || r["delivery_failing"] != true {
		t.Errorf("record: %v", r)
	}
	if r["top_reason_count"] != 6 || r["port25_blocked"] != true {
		t.Errorf("reason: %v x%v", r["top_reason"], r["top_reason_count"])
	}
}

func TestMailQueueHealthyAndCount(t *testing.T) {
	files := map[string]string{
		"/usr/sbin/postfix": "ELF",
		"/var/log/mail.log": "postfix/smtp[9]: A: to=<a@x>, status=deferred (421 later)\npostfix/smtp[9]: B: to=<b@x>, status=sent (250 ok)\n",
	}
	f := collectMailQueue(context.Background(), testEnv(t, files, fakeRunner{}))
	if r := f.Records[0].Fields; r["delivery_failing"] != false || r["queued"] != 0 {
		t.Errorf("record: %v", r)
	}
	for in, want := range map[string]int{"-- 12 Kbytes in 30 Requests.": 30, "Mail queue is empty": 0, "17\n": 17} {
		if n, ok := queueCount(in); !ok || n != want {
			t.Errorf("queueCount(%q) = %d %v", in, n, ok)
		}
	}
}

// TestMailQueueNoSummaryIsUnknown: as non-root the spool is unreadable and
// postqueue is asked; if its summary line is missing the size is unknown,
// never 0.
func TestMailQueueNoSummaryIsUnknown(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads the spool")
	}
	env := testEnv(t, map[string]string{"/usr/sbin/postfix": "ELF", "/var/spool/postfix/deferred/A/A1": "x"}, fakeRunner{
		"postqueue -p": {Stdout: "A1B2C3*    1234 Thu Dec 10 10:00:00  a@example.org\n                                         b@example.org\n"},
	})
	env.Vis = NewVisibility()
	env.Files.Vis = env.Vis
	d := filepath.Join(env.Files.Root, "var/spool/postfix/deferred")
	if err := os.Chmod(d, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(d, 0o755) })
	r := collectMailQueue(context.Background(), env).Records[0].Fields
	if r["queue_unknown"] != true {
		t.Errorf("record: %v", r)
	}
}
