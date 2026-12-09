package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/rmmartins/onduty/internal/collect"
	"github.com/rmmartins/onduty/internal/config"
	"github.com/rmmartins/onduty/internal/playbook"
	"github.com/rmmartins/onduty/internal/report"
)

func sampleReport() *report.Report {
	facts := collect.Facts{"host": {Name: "host", Status: collect.StatusOK, Records: []collect.Record{{Fields: map[string]any{
		"hostname": "db-prod-7.acme.internal", "os": "Debian 12", "kernel": "6.1", "uptime_h": "3d", "ncpu": 4,
	}}}}}
	return report.Build("test", time.Now(), facts, 7, []*playbook.Finding{{
		ID: "service-down", Title: "Service installed but not running", Severity: playbook.Critical,
		Summary: "mysql is installed but not running",
		Evidence: []collect.Evidence{
			{Source: "/var/log/mysql/error.log", Excerpt: "[ERROR] Access denied for user 'app'@'10.0.4.17' (using password: YES)\nconfig: password=Hunter2!x"},
			{Source: "/proc/*/cmdline", Excerpt: "backup.sh --token=tok_abcdef123456 --notify dba@acme.com DATABASE_URL=mysql://app:S3cr3t@db-prod-7.acme.internal/shop"},
		},
	}})
}

func TestBuildPromptMasksEverythingSensitive(t *testing.T) {
	pr := BuildPrompt(sampleReport(), config.Mask{IPs: true, Emails: true})
	for _, leak := range []string{"Hunter2!x", "tok_abcdef123456", "S3cr3t", "dba@acme.com", "10.0.4.17", "db-prod-7.acme.internal"} {
		if strings.Contains(pr.User, leak) {
			t.Errorf("prompt leaks %q:\n%s", leak, pr.User)
		}
	}
	for _, keep := range []string{"[E1]", "[E2]", "mysql is installed but not running", "Access denied for user"} {
		if !strings.Contains(pr.User, keep) {
			t.Errorf("prompt lost %q", keep)
		}
	}
	if !strings.Contains(pr.MaskReport, "SECRET") || !strings.Contains(pr.MaskReport, "IP") {
		t.Errorf("mask report: %s", pr.MaskReport)
	}
}

func TestUnknownCitations(t *testing.T) {
	r := sampleReport()
	if bad := UnknownCitations("mysql is down [E1]; see also [E2, E7] and E9 outside brackets", r); len(bad) != 1 || bad[0] != "E7" {
		t.Fatalf("got %v", bad)
	}
}

// fakeAPI records the request and replies with body.
func fakeAPI(t *testing.T, status int, body string, got *map[string]any, hdr *http.Header) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if got != nil {
			_ = json.Unmarshal(b, got)
		}
		if hdr != nil {
			*hdr = r.Header.Clone()
		}
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
}

const okBody = `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5",
 "content":[{"type":"thinking","thinking":"","signature":"x"},{"type":"text","text":"mysql is down because of bad credentials [E1]."}],
 "stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`

func TestAnthropicRequestAndResponse(t *testing.T) {
	var req map[string]any
	var hdr http.Header
	srv := fakeAPI(t, 200, okBody, &req, &hdr)
	defer srv.Close()
	p := NewAnthropic("sk-test-key", "", 0, option.WithBaseURL(srv.URL), option.WithMaxRetries(0))

	r := sampleReport()
	sum, note, err := Summarize(context.Background(), p, r, config.Mask{IPs: true, Emails: true})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Text != "mysql is down because of bad credentials [E1]." || sum.Model != "claude-opus-5-5" {
		t.Fatalf("summary: %+v", sum)
	}
	if !strings.Contains(note, "Masked before sending") || strings.Contains(note, "Warning") {
		t.Errorf("note: %s", note)
	}
	if hdr.Get("Authorization") != "Bearer sk-test-key" || hdr.Get("Anthropic-Version") == "" {
		t.Errorf("headers: auth=%q version=%q", hdr.Get("Authorization"), hdr.Get("Anthropic-Version"))
	}
	if !strings.Contains(hdr.Get("Anthropic-Beta"), "server-side-fallback-2026-07-01") {
		t.Errorf("fallback beta header missing: %q", hdr.Get("Anthropic-Beta"))
	}
	if req["model"] != "claude-opus-5-5" || req["fallbacks"] != "default" || req["max_tokens"] != float64(16000) {
		t.Errorf("request: model=%v fallbacks=%v max_tokens=%v", req["model"], req["fallbacks"], req["max_tokens"])
	}
	if _, ok := req["thinking"]; ok {
		t.Error("thinking must be left unset on Opus 5.5")
	}
	raw, _ := json.Marshal(req)
	for _, leak := range []string{"Hunter2!x", "S3cr3t", "tok_abcdef123456", "10.0.4.17", "dba@acme.com"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("request body leaks %q", leak)
		}
	}
}

func TestAnthropicRefusalAndErrors(t *testing.T) {
	refusal := `{"id":"m","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],
	  "stop_reason":"refusal","stop_details":{"type":"refusal","category":"cyber","explanation":"x"},"usage":{"input_tokens":1,"output_tokens":0}}`
	cases := []struct {
		status int
		body   string
		want   string
	}{
		{200, refusal, "declined"},
		{401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, "invalid API key"},
		{429, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`, "rate limited"},
	}
	for _, tc := range cases {
		srv := fakeAPI(t, tc.status, tc.body, nil, nil)
		p := NewAnthropic("k", "", 0, option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
		_, err := p.Complete(context.Background(), "s", "u")
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("status %d: err = %v, want %q", tc.status, err, tc.want)
		}
	}
}

func TestNewWithoutKey(t *testing.T) {
	if _, err := New(config.LLM{Provider: "anthropic"}); !errors.Is(err, ErrNoCredentials) {
		t.Fatalf("err = %v", err)
	}
	if _, err := New(config.LLM{Provider: "ollama", APIKey: "x"}); err == nil {
		t.Fatal("ollama is not implemented yet and should say so")
	}
}
