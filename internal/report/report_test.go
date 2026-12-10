package report

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ricmmartins/onduty/internal/collect"
	"github.com/ricmmartins/onduty/internal/playbook"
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
