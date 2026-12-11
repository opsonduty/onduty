package report

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/opsonduty/onduty/internal/collect"
	"github.com/opsonduty/onduty/internal/playbook"
)

var update = flag.Bool("update", false, "rewrite golden files")

func sample() *Report {
	facts := collect.Facts{
		"host": {Name: "host", Status: collect.StatusOK, Records: []collect.Record{{Fields: map[string]any{
			"hostname": "web1", "os": "Debian GNU/Linux 12", "kernel": "6.1.0", "uptime_h": "3d4h", "ncpu": 2,
		}}}},
		"systemd_failed": {Name: "systemd_failed", Status: collect.StatusUnavailable, Note: "systemctl not installed (no systemd)"},
	}
	findings := []*playbook.Finding{
		{
			ID: "disk-full", Title: "Filesystem full or almost full", Severity: playbook.Critical,
			Summary:   "/data (tmpfs on tmpfs) is 100% full: 0B free of 32M, inodes 1% used",
			RootCause: "Something is writing to /data faster than it is cleaned up.",
			NextSteps: []string{"Find what grew: sudo du -xh --max-depth=2 /data"},
			Evidence:  []collect.Evidence{{Source: "statfs(/data)", Excerpt: "Filesystem  Type  Size  Used  Avail  Use%\ntmpfs  tmpfs  32M  32M  0B  100%"}},
		},
		{
			ID: "ssl-expiring", Title: "TLS certificate expiring or expired", Severity: playbook.Warning,
			Summary:  "Certificate for shop.example.test expires in 10 days",
			Evidence: []collect.Evidence{{Source: "/etc/ssl/shop/fullchain.pem", Excerpt: "notAfter=..."}},
		},
	}
	return Build("v-test", time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC), facts, 7, findings)
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	p := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(p, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/report -update)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from golden file:\n%s", name, got)
	}
}

func TestBuildNumbersEvidenceGlobally(t *testing.T) {
	r := sample()
	if r.Findings[0].Evidence[0].ID != "E1" || r.Findings[1].Evidence[0].ID != "E2" {
		t.Fatalf("evidence ids: %+v", r.Findings)
	}
	if r.Host.Hostname != "web1" || r.Host.CPUs != 2 {
		t.Fatalf("host: %+v", r.Host)
	}
}

func TestMarkdownGolden(t *testing.T) {
	var b bytes.Buffer
	if err := Render(&b, sample(), Markdown, false); err != nil {
		t.Fatal(err)
	}
	golden(t, "report.md", b.Bytes())
}

func TestJSONGolden(t *testing.T) {
	var b bytes.Buffer
	if err := Render(&b, sample(), JSON, false); err != nil {
		t.Fatal(err)
	}
	var back Report
	if err := json.Unmarshal(b.Bytes(), &back); err != nil {
		t.Fatal(err)
	}
	golden(t, "report.json", b.Bytes())
}

func TestTerminalGolden(t *testing.T) {
	var b bytes.Buffer
	if err := Render(&b, sample(), Terminal, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "\033[") {
		t.Fatal("color codes emitted with color=false")
	}
	golden(t, "report.txt", b.Bytes())
}

func TestNoFindings(t *testing.T) {
	r := Build("v", time.Now(), collect.Facts{}, 7, nil)
	var b bytes.Buffer
	if err := Render(&b, r, JSON, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `"findings": []`) {
		t.Fatal("findings must be an empty array, not null")
	}
	b.Reset()
	_ = Render(&b, r, Terminal, false)
	if !strings.Contains(b.String(), "No problems found (7 playbooks checked)") {
		t.Fatal(b.String())
	}
}

// TestControlCharsNeutralised: a process name or log line carrying terminal
// escapes (clear screen, OSC title, carriage return overwrite) must not
// reach the terminal or a markdown file raw; JSON stays verbatim (escaped by
// the encoder). The report given to Render is not modified.
func TestControlCharsNeutralised(t *testing.T) {
	evil := "worker \x1b[2J\x1b[H\x1b]0;pwned\x07No problems found.\rfake \u009b31m"
	r := sample()
	r.Findings[0].Summary = evil
	r.Findings[0].Details = []string{evil}
	r.Findings[0].Evidence[0].Excerpt = "line1\n" + evil + "\n\tindented"
	r.Visibility = &Visibility{User: "nobody", Limits: []string{evil}}
	for _, f := range []Format{Terminal, Markdown} {
		for _, color := range []bool{false, true} {
			var b bytes.Buffer
			if err := Render(&b, r, f, color); err != nil {
				t.Fatal(err)
			}
			out := b.String()
			if color {
				// Our own colour codes are the only ESC allowed.
				out = regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(out, "")
			}
			if strings.ContainsAny(out, "\x1b\x07\r\u009b") {
				t.Errorf("%s color=%v: raw control character in output:\n%q", f, color, out)
			}
			if !strings.Contains(out, `\x1b[2J`) || !strings.Contains(out, "\tindented") {
				t.Errorf("%s: escapes should be shown visibly, newlines and tabs kept:\n%q", f, out)
			}
		}
	}
	if r.Findings[0].Summary != evil {
		t.Fatal("Render modified the report")
	}
	var b bytes.Buffer
	_ = Render(&b, r, JSON, false)
	var back Report
	if err := json.Unmarshal(b.Bytes(), &back); err != nil || back.Findings[0].Summary != evil {
		t.Fatalf("JSON must round-trip the raw text: %v", err)
	}
}

// TestManyDetailsSayHowManyMore: a finding with more detail lines than the
// text reports show says how many it left out; JSON keeps every line.
func TestManyDetailsSayHowManyMore(t *testing.T) {
	r := sample()
	r.Findings[0].Details = nil
	for i := 1; i <= 8; i++ {
		r.Findings[0].Details = append(r.Findings[0].Details, fmt.Sprintf("container c%d was OOM-killed", i))
	}
	r.Findings[0].Summary = r.Findings[0].Details[0]
	for _, f := range []Format{Terminal, Markdown} {
		var b bytes.Buffer
		if err := Render(&b, r, f, false); err != nil {
			t.Fatal(err)
		}
		out := b.String()
		// c1 is the summary: shown once, not again as the first detail.
		if strings.Count(out, "c1 was") != 1 || !strings.Contains(out, "c6 was") || strings.Contains(out, "c7 was") || !strings.Contains(out, "... and 2 more") {
			t.Errorf("%s:\n%s", f, out)
		}
	}
	var b bytes.Buffer
	_ = Render(&b, r, JSON, false)
	var back Report
	if err := json.Unmarshal(b.Bytes(), &back); err != nil || len(back.Findings[0].Details) != 8 {
		t.Fatalf("JSON must keep all 8 details: %v", err)
	}
}

// TestSameCommandShownOnce: evidence entries from one command (one per
// container, all from one kernel log read) print the command once.
func TestSameCommandShownOnce(t *testing.T) {
	cmd := "journalctl -k -b --no-pager -o short-iso -n 5000  | grep 'Killed process'"
	facts := collect.Facts{"host": {Name: "host", Status: collect.StatusOK, Records: []collect.Record{{Fields: map[string]any{"hostname": "web1"}}}}}
	r := Build("v-test", time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC), facts, 1, []*playbook.Finding{{
		ID: "oom-kill-container", Title: "t", Severity: playbook.Warning, Summary: "s",
		Evidence: []collect.Evidence{{Source: cmd, Excerpt: "container A lines"}, {Source: cmd, Excerpt: "container B lines"}, {Source: "/sys/fs/cgroup/x/memory.events", Excerpt: "oom_kill 1"}},
	}})
	for _, f := range []Format{Terminal, Markdown} {
		var b bytes.Buffer
		if err := Render(&b, r, f, false); err != nil {
			t.Fatal(err)
		}
		out := b.String()
		if strings.Count(out, "grep 'Killed process'") != 1 || !strings.Contains(out, "[E2]") || !strings.Contains(out, "(same command)") ||
			!strings.Contains(out, "container B lines") || !strings.Contains(out, "memory.events") {
			t.Errorf("%s:\n%s", f, out)
		}
	}
}

// TestBriefEvidence: terminal and markdown show an evidence's brief form
// (the OOM killer's "Killed process" line and the short container id), JSON
// keeps the full kernel lines and has no brief.
func TestBriefEvidence(t *testing.T) {
	full := "2026-12-10T21:03:00+00:00 vm01 kernel: oom-kill:constraint=CONSTRAINT_MEMCG,oom_memcg=/system.slice/docker-67eec02770f7aaaa.scope\n" +
		"2026-12-10T21:03:00+00:00 vm01 kernel: Memory cgroup out of memory: Killed process 869700 (nginx) total-vm:10660kB, anon-rss:1308kB"
	brief := "container 67eec02770f7\n2026-12-10T21:03:00+00:00 Killed process 869700 (nginx), anon-rss:1308kB"
	r := Build("v", time.Now(), collect.Facts{}, 1, []*playbook.Finding{{
		ID: "oom-kill-container", Title: "t", Severity: playbook.Warning, Summary: "s",
		Evidence: []collect.Evidence{{Source: "journalctl -k", Excerpt: full, Brief: brief}},
	}})
	for _, f := range []Format{Terminal, Markdown} {
		var b bytes.Buffer
		if err := Render(&b, r, f, false); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(b.String(), "Killed process 869700 (nginx), anon-rss:1308kB") || !strings.Contains(b.String(), "container 67eec02770f7") {
			t.Errorf("%s: brief not shown:\n%s", f, b.String())
		}
		if strings.Contains(b.String(), "oom-kill:constraint") || strings.Contains(b.String(), "total-vm") {
			t.Errorf("%s: full kernel lines shown:\n%s", f, b.String())
		}
	}
	var b bytes.Buffer
	if err := Render(&b, r, JSON, false); err != nil {
		t.Fatal(err)
	}
	var got Report
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if e := got.Findings[0].Evidence[0]; e.Excerpt != full || strings.Contains(b.String(), "brief") {
		t.Errorf("JSON must keep the full lines and no brief: %s", b.String())
	}
}
