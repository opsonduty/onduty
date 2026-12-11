package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/opsonduty/onduty/internal/collect"
	"github.com/opsonduty/onduty/internal/config"
	"github.com/opsonduty/onduty/internal/playbook"
	"github.com/opsonduty/onduty/internal/report"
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

func TestPromptStatesWhoRanAndUncitableLimits(t *testing.T) {
	r := sampleReport()
	r.Visibility = &report.Visibility{User: "root", UID: 0, Limits: []string{"kernel log: dmesg is not permitted"}}
	pr := BuildPrompt(r, config.Mask{})
	if !strings.Contains(pr.User, "onduty ran as root, uid 0") || !strings.Contains(pr.User, "do not cite an E-id") {
		t.Fatalf("prompt:\n%s", pr.User)
	}
	if strings.Contains(pr.User, "without full privileges") {
		t.Fatal("a root run must not be described as lacking privileges")
	}
}

func TestSystemPromptStructure(t *testing.T) {
	for _, want := range []string{"at most 200 words", "**Verdict:**", "**Root cause chain:**", "**Next steps:**", "At most 3 steps", "never cite\n  an E-id"} {
		if !strings.Contains(SystemPrompt, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
}

func TestLongSummaryIsNoted(t *testing.T) {
	long := strings.Repeat("word ", 300) + "[E1]"
	f := newFake(t, reply{200, `{"model":"claude-sonnet-5-5","content":[{"type":"text","text":"` + long + `"}],"stop_reason":"end_turn"}`, nil})
	p, _ := f.provider("")
	_, note, err := Summarize(context.Background(), p, sampleReport(), config.Mask{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(note, "ran long (301 words, asked for at most 200)") {
		t.Fatalf("note: %s", note)
	}
}

func TestUnknownCitations(t *testing.T) {
	r := sampleReport()
	if bad := UnknownCitations("mysql is down [E1]; see also [E2, E7] and E9 outside brackets", r); len(bad) != 1 || bad[0] != "E7" {
		t.Fatalf("got %v", bad)
	}
	// Parentheses count too: qwen2.5:3b wrote "(possibly systemd not
	// installed, E4)" for a report with E1-E3, and it went unflagged.
	if bad := UnknownCitations("OOM -> nginx down (E1, E2) (possibly systemd not installed, E4) [E5]", r); len(bad) != 2 || bad[0] != "E4" || bad[1] != "E5" {
		t.Fatalf("got %v", bad)
	}
	// Not citations: words that merely start with E and digits.
	if bad := UnknownCitations("errno (E2BIG) and [E1x]", r); len(bad) != 0 {
		t.Fatalf("got %v", bad)
	}
}

// fakeAPI answers each call with the next (status, body) and records requests.
type fakeAPI struct {
	srv     *httptest.Server
	replies []reply
	reqs    []map[string]any
	hdrs    []http.Header
	urls    []string // path and query of each request
}

type reply struct {
	status int
	body   string
	header map[string]string
}

func newFake(t *testing.T, replies ...reply) *fakeAPI {
	f := &fakeAPI{replies: replies}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		f.reqs = append(f.reqs, m)
		f.hdrs = append(f.hdrs, r.Header.Clone())
		f.urls = append(f.urls, r.URL.RequestURI())
		rp := f.replies[min(len(f.reqs)-1, len(f.replies)-1)]
		for k, v := range rp.header {
			w.Header().Set(k, v)
		}
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(rp.status)
		_, _ = io.WriteString(w, rp.body)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPI) provider(model string) (*Anthropic, *[]time.Duration) {
	p := NewAnthropic("sk-test-key", model, 0)
	p.BaseURL = f.srv.URL
	var slept []time.Duration
	p.Sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	return p, &slept
}

func okBody(model string) string {
	return `{"id":"msg_1","type":"message","role":"assistant","model":"` + model + `",
 "content":[{"type":"thinking","thinking":"","signature":"x"},{"type":"text","text":"mysql is down because of bad credentials [E1]."}],
 "stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`
}

const refusalBody = `{"id":"m","type":"message","role":"assistant","model":"claude-sonnet-5-5","content":[],
  "stop_reason":"refusal","stop_details":{"type":"refusal","category":"cyber","explanation":"x"},"usage":{"input_tokens":1,"output_tokens":0}}`

func TestAnthropicRequestAndResponse(t *testing.T) {
	f := newFake(t, reply{200, okBody("claude-sonnet-5-5"), nil})
	p, _ := f.provider("")
	sum, note, err := Summarize(context.Background(), p, sampleReport(), config.Mask{IPs: true, Emails: true})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Text != "mysql is down because of bad credentials [E1]." || sum.Model != "claude-sonnet-5-5" {
		t.Fatalf("summary: %+v", sum)
	}
	if !strings.Contains(note, "Masked before sending") || strings.Contains(note, "Warning") {
		t.Errorf("note: %s", note)
	}
	h, req := f.hdrs[0], f.reqs[0]
	if h.Get("X-Api-Key") != "sk-test-key" || h.Get("Anthropic-Version") != "2026-10-21" || h.Get("Content-Type") != "application/json" {
		t.Errorf("headers: %v", h)
	}
	if req["model"] != "claude-sonnet-5-5" || req["max_tokens"] != float64(16000) {
		t.Errorf("request: model=%v max_tokens=%v", req["model"], req["max_tokens"])
	}
	if oc, _ := req["output_config"].(map[string]any); oc["effort"] != "medium" {
		t.Errorf("output_config = %v", req["output_config"])
	}
	for _, unwanted := range []string{"thinking", "temperature", "fallbacks"} {
		if _, ok := req[unwanted]; ok {
			t.Errorf("request must not send %q", unwanted)
		}
	}
	raw, _ := json.Marshal(req)
	for _, leak := range []string{"Hunter2!x", "S3cr3t", "tok_abcdef123456", "10.0.4.17", "dba@acme.com", "db-prod-7"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("request body leaks %q", leak)
		}
	}
}

func TestRefusalFallsBackOnce(t *testing.T) {
	f := newFake(t, reply{200, refusalBody, nil}, reply{200, okBody("claude-sonnet-5"), nil})
	p, _ := f.provider("claude-sonnet-5-5")
	c, err := p.Complete(context.Background(), "s", "u")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.reqs) != 2 || f.reqs[1]["model"] != "claude-sonnet-5" {
		t.Fatalf("expected one fallback call to claude-sonnet-5, got %v", f.reqs)
	}
	if c.Model != "claude-sonnet-5" || !strings.Contains(c.Note, "declined (cyber); answered by fallback claude-sonnet-5") {
		t.Errorf("completion: %+v", c)
	}
}

func TestRefusalTwiceIsAnError(t *testing.T) {
	f := newFake(t, reply{200, refusalBody, nil})
	p, _ := f.provider("claude-sonnet-5-5")
	_, err := p.Complete(context.Background(), "s", "u")
	if err == nil || !strings.Contains(err.Error(), "both declined") || len(f.reqs) != 2 {
		t.Fatalf("err=%v calls=%d", err, len(f.reqs))
	}
}

func TestRetries(t *testing.T) {
	overloaded := reply{529, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`, map[string]string{"retry-after": "3"}}
	f := newFake(t, overloaded, reply{200, okBody("claude-sonnet-5-5"), nil})
	p, slept := f.provider("")
	if _, err := p.Complete(context.Background(), "s", "u"); err != nil {
		t.Fatal(err)
	}
	if len(f.reqs) != 2 || len(*slept) != 1 || (*slept)[0] != 3*time.Second {
		t.Fatalf("calls=%d slept=%v (want one retry after retry-after=3s)", len(f.reqs), *slept)
	}

	// Persistent 429: 1 call + MaxRetries retries, then a clear error.
	f = newFake(t, reply{429, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`, nil})
	p, _ = f.provider("")
	_, err := p.Complete(context.Background(), "s", "u")
	if err == nil || !strings.Contains(err.Error(), "rate limited") || len(f.reqs) != 3 {
		t.Fatalf("err=%v calls=%d", err, len(f.reqs))
	}

	// 401 is never retried.
	f = newFake(t, reply{401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, nil})
	p, _ = f.provider("")
	_, err = p.Complete(context.Background(), "s", "u")
	if err == nil || !strings.Contains(err.Error(), "invalid API key") || len(f.reqs) != 1 {
		t.Fatalf("err=%v calls=%d", err, len(f.reqs))
	}
}

func TestCertificateErrorsAreNotRetried(t *testing.T) {
	// httptest's TLS server uses a self-signed cert the client does not trust.
	calls := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++ }))
	defer srv.Close()
	p := NewAnthropic("k", "", 0)
	p.BaseURL = srv.URL
	slept := 0
	p.Sleep = func(context.Context, time.Duration) error { slept++; return nil }
	_, err := p.Complete(context.Background(), "s", "u")
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("err = %v", err)
	}
	if slept != 0 || calls != 0 {
		t.Fatalf("certificate failure was retried (slept %d times, %d requests reached the server)", slept, calls)
	}
}

func noEnv(string) string { return "" }

func TestNewWithoutKey(t *testing.T) {
	if _, err := New(config.LLM{Provider: "anthropic"}, noEnv); !errors.Is(err, ErrNoCredentials) {
		t.Fatalf("err = %v", err)
	}
	for _, name := range []string{"openai", "azure", "openrouter", "gemini", "groq"} {
		_, err := New(config.LLM{Provider: name, Model: "m", BaseURL: map[string]string{"azure": "https://r.openai.azure.com"}[name]}, noEnv)
		if !errors.Is(err, ErrNoCredentials) || !strings.Contains(err.Error(), Presets[name].KeyEnv) {
			t.Errorf("%s without key: err = %v", name, err)
		}
	}
	// Local and self-hosted servers need no key.
	if _, err := New(config.LLM{Provider: "ollama", Model: "m"}, noEnv); err != nil {
		t.Errorf("ollama: %v", err)
	}
	if _, err := New(config.LLM{Provider: "openai", Model: "m", BaseURL: "http://10.0.0.5:8000/v1"}, noEnv); err != nil {
		t.Errorf("self-hosted openai-compatible: %v", err)
	}
}

func TestNewNeedsModelAndKnownProvider(t *testing.T) {
	if _, err := New(config.LLM{Provider: "ollama"}, noEnv); err == nil || !strings.Contains(err.Error(), "needs a model") {
		t.Errorf("ollama without model: %v", err)
	}
	if _, err := New(config.LLM{Provider: "azure", Model: "d"}, func(string) string { return "k" }); err == nil || !strings.Contains(err.Error(), "needs a base URL") {
		t.Errorf("azure without base URL: %v", err)
	}
	if _, err := New(config.LLM{Provider: "bard"}, noEnv); err == nil || !strings.Contains(err.Error(), "anthropic, azure, gemini, groq, ollama, openai, openrouter") {
		t.Errorf("unknown provider: %v", err)
	}
}

// TestKeysStayWithTheirProvider: a key exported for one company is never
// sent to another.
func TestKeysStayWithTheirProvider(t *testing.T) {
	env := map[string]string{"OPENAI_API_KEY": "sk-openai", "ANTHROPIC_API_KEY": "sk-ant"}
	getenv := func(k string) string { return env[k] }
	for _, name := range []string{"groq", "gemini", "openrouter"} {
		if _, err := New(config.LLM{Provider: name, Model: "m"}, getenv); !errors.Is(err, ErrNoCredentials) {
			t.Errorf("%s used another provider's key: %v", name, err)
		}
	}
	p, err := New(config.LLM{Provider: "ollama", Model: "m"}, getenv)
	if err != nil || p.(*OpenAI).apiKey != "" {
		t.Errorf("ollama got a key: %v", err)
	}
}

// TestPromptCapsUnreadablePaths: a long permission-denied list is capped,
// not sent whole (it would cost tokens and bury the findings).
func TestPromptCapsUnreadablePaths(t *testing.T) {
	r := sampleReport()
	var ps []string
	for i := 0; i < 400; i++ {
		ps = append(ps, fmt.Sprintf("/var/log/app%03d.log", i))
	}
	r.Visibility = &report.Visibility{User: "nobody", UID: 65534, Unreadable: ps}
	pr := BuildPrompt(r, config.Mask{})
	if strings.Count(pr.User, "/var/log/app") != maxPromptPaths || !strings.Contains(pr.User, "and 370 more") {
		t.Fatalf("paths in prompt: %d", strings.Count(pr.User, "/var/log/app"))
	}
}

// TestPromptCapsDetails: the prompt carries the first few detail lines and
// a count, like the text reports.
func TestPromptCapsDetails(t *testing.T) {
	r := sampleReport()
	r.Findings[0].Details = nil
	for i := 1; i <= 9; i++ {
		r.Findings[0].Details = append(r.Findings[0].Details, fmt.Sprintf("detail-%d", i))
	}
	r.Findings[0].Summary = "detail-1"
	pr := BuildPrompt(r, config.Mask{})
	if strings.Count(pr.User, "detail-1") != 1 || !strings.Contains(pr.User, "detail-6") || strings.Contains(pr.User, "detail-7") || !strings.Contains(pr.User, "... and 3 more like these") {
		t.Fatalf("prompt:\n%s", pr.User)
	}
}
