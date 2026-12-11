package llm

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/opsonduty/onduty/internal/config"
)

// presetCase is what each preset must put on the wire.
type presetCase struct {
	provider  string
	baseURL   string // config base_url ("" = preset default)
	keyEnv    string // variable the key is read from ("" = none sent)
	path      string // request path + query the server must see
	authHdr   string // header carrying the key
	authValue string
	maxField  string // max_tokens or max_completion_tokens
}

var presetCases = []presetCase{
	{"openai", "", "OPENAI_API_KEY", "/v1/chat/completions", "Authorization", "Bearer sk-test", "max_completion_tokens"},
	{"openai", "http://10.1.2.3:8000/v1", "OPENAI_API_KEY", "/v1/chat/completions", "Authorization", "Bearer sk-test", "max_tokens"},
	{"ollama", "", "", "/v1/chat/completions", "", "", "max_tokens"},
	{"azure", "https://res.openai.azure.com", "AZURE_OPENAI_API_KEY", "/openai/deployments/m-1/chat/completions?api-version=2024-10-21", "Api-Key", "sk-test", "max_completion_tokens"},
	{"azure", "https://res.openai.azure.com/openai/v1", "AZURE_OPENAI_API_KEY", "/openai/v1/chat/completions", "Api-Key", "sk-test", "max_completion_tokens"},
	{"openrouter", "", "OPENROUTER_API_KEY", "/api/v1/chat/completions", "Authorization", "Bearer sk-test", "max_tokens"},
	{"gemini", "", "GEMINI_API_KEY", "/v1beta/openai/chat/completions", "Authorization", "Bearer sk-test", "max_tokens"},
	{"groq", "", "GROQ_API_KEY", "/openai/v1/chat/completions", "Authorization", "Bearer sk-test", "max_tokens"},
}

func (c presetCase) name() string { return c.provider + " " + c.baseURL }

// openaiAt builds the preset's provider and points it at the fake server,
// keeping the preset's path and query.
func openaiAt(t *testing.T, f *fakeAPI, c presetCase) *OpenAI {
	t.Helper()
	env := map[string]string{"OPENAI_API_KEY": "", c.keyEnv: "sk-test"}
	p, err := New(config.LLM{Provider: c.provider, Model: "m-1", BaseURL: c.baseURL, MaxTokens: 16000}, func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("%s: %v", c.name(), err)
	}
	o := p.(*OpenAI)
	u, _ := url.Parse(o.URL)
	fu, _ := url.Parse(f.srv.URL)
	u.Scheme, u.Host = fu.Scheme, fu.Host
	o.URL = u.String()
	o.Sleep = func(context.Context, time.Duration) error { return nil }
	return o
}

func chatBody(model, content, finish string) string {
	b, _ := json.Marshal(map[string]any{
		"id": "c1", "object": "chat.completion", "model": model,
		"choices": []map[string]any{{"index": 0, "message": map[string]any{"role": "assistant", "content": content}, "finish_reason": finish}},
	})
	return string(b)
}

func TestOpenAIPresetsRequest(t *testing.T) {
	for _, c := range presetCases {
		t.Run(c.name(), func(t *testing.T) {
			f := newFake(t, reply{200, chatBody("m-1", "mysql is down because of bad credentials [E1].", "stop"), nil})
			p := openaiAt(t, f, c)
			sum, note, err := Summarize(context.Background(), p, sampleReport(), config.Mask{IPs: true, Emails: true})
			if err != nil {
				t.Fatal(err)
			}
			if sum.Provider != c.provider || sum.Model != "m-1" || !strings.Contains(sum.Text, "[E1]") {
				t.Errorf("summary: %+v", sum)
			}
			if !strings.Contains(note, "Masked before sending") || strings.Contains(note, "Warning") {
				t.Errorf("note: %s", note)
			}
			if f.urls[0] != c.path {
				t.Errorf("request URL %s, want %s", f.urls[0], c.path)
			}
			h := f.hdrs[0]
			for _, k := range []string{"Authorization", "Api-Key", "X-Api-Key"} {
				want := ""
				if k == c.authHdr {
					want = c.authValue
				}
				if got := h.Get(k); got != want {
					t.Errorf("header %s = %q, want %q", k, got, want)
				}
			}
			if h.Get("Content-Type") != "application/json" || h.Get("User-Agent") != "onduty" {
				t.Errorf("headers: %v", h)
			}
			req := f.reqs[0]
			if req["model"] != "m-1" || req[c.maxField] != float64(16000) {
				t.Errorf("body: model=%v %s=%v", req["model"], c.maxField, req[c.maxField])
			}
			for _, other := range []string{"max_tokens", "max_completion_tokens", "temperature", "output_config", "system"} {
				if _, ok := req[other]; ok && other != c.maxField {
					t.Errorf("body must not send %q", other)
				}
			}
			msgs, _ := req["messages"].([]any)
			if len(msgs) != 2 {
				t.Fatalf("messages: %v", req["messages"])
			}
			m0, m1 := msgs[0].(map[string]any), msgs[1].(map[string]any)
			if m0["role"] != "system" || m0["content"] != SystemPrompt || m1["role"] != "user" || !strings.Contains(m1["content"].(string), "[E1]") {
				t.Errorf("messages: %v", msgs)
			}
			raw, _ := json.Marshal(req)
			for _, leak := range []string{"Hunter2!x", "S3cr3t", "tok_abcdef123456", "10.0.4.17", "dba@acme.com", "db-prod-7"} {
				if strings.Contains(string(raw), leak) {
					t.Errorf("request body leaks %q", leak)
				}
			}
		})
	}
}

func TestOpenAIPresetsErrors(t *testing.T) {
	for _, c := range presetCases {
		t.Run(c.name(), func(t *testing.T) {
			// 401: not retried; names the variable the key came from.
			f := newFake(t, reply{401, `{"error":{"message":"Incorrect API key provided","type":"invalid_request_error","code":"invalid_api_key"}}`, nil})
			_, err := openaiAt(t, f, c).Complete(context.Background(), "s", "u")
			want := "invalid API key"
			if c.keyEnv != "" {
				want += " (check " + c.keyEnv + ")"
			}
			if err == nil || !strings.Contains(err.Error(), c.provider+": "+want) || len(f.reqs) != 1 {
				t.Errorf("401: err=%v calls=%d", err, len(f.reqs))
			}

			// 429 then success: retried after retry-after.
			f = newFake(t, reply{429, `{"error":{"message":"Rate limit reached","type":"rate_limit_exceeded"}}`, map[string]string{"retry-after": "2"}},
				reply{200, chatBody("m-1", "ok [E1]", "stop"), nil})
			p := openaiAt(t, f, c)
			var slept []time.Duration
			p.Sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
			if _, err := p.Complete(context.Background(), "s", "u"); err != nil || len(f.reqs) != 2 || len(slept) != 1 || slept[0] != 2*time.Second {
				t.Errorf("429 retry: err=%v calls=%d slept=%v", err, len(f.reqs), slept)
			}

			// Persistent 503: 1 call + MaxRetries, then the error.
			f = newFake(t, reply{503, `{"error":{"message":"busy"}}`, nil})
			if _, err := openaiAt(t, f, c).Complete(context.Background(), "s", "u"); err == nil || !strings.Contains(err.Error(), "HTTP 503") || len(f.reqs) != 3 {
				t.Errorf("503: err=%v calls=%d", err, len(f.reqs))
			}

			// 404 keeps the server's own message (Ollama: "try pulling it first").
			f = newFake(t, reply{404, `{"error":{"message":"model \"m-1\" not found, try pulling it first","type":"api_error"}}`, nil})
			if _, err := openaiAt(t, f, c).Complete(context.Background(), "s", "u"); err == nil || !strings.Contains(err.Error(), "model not found") || !strings.Contains(err.Error(), "try pulling it first") {
				t.Errorf("404: err=%v", err)
			}

			// Bad JSON on 200.
			f = newFake(t, reply{200, `not json`, nil})
			if _, err := openaiAt(t, f, c).Complete(context.Background(), "s", "u"); err == nil || !strings.Contains(err.Error(), "bad response JSON") {
				t.Errorf("bad JSON: err=%v", err)
			}
		})
	}
}

func TestOpenAIErrorShapes(t *testing.T) {
	for body, want := range map[string]string{
		`[{"error":{"code":400,"message":"API key not valid","status":"INVALID_ARGUMENT"}}]`: "HTTP 400 INVALID_ARGUMENT: API key not valid", // gemini
		`{"error":"model is required"}`:                         "HTTP 400: model is required",    // plain string
		`{"error":{"code":"DeploymentNotFound","message":"x"}}`: "HTTP 400 DeploymentNotFound: x", // azure
	} {
		f := newFake(t, reply{400, body, nil})
		_, err := openaiAt(t, f, presetCases[0]).Complete(context.Background(), "s", "u")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err=%v, want %q", body, err, want)
		}
	}
}

func TestOpenAIRefusal(t *testing.T) {
	refused := `{"model":"m-1","choices":[{"message":{"role":"assistant","content":null,"refusal":"I can't help with that."},"finish_reason":"stop"}]}`
	filtered := chatBody("m-1", "", "content_filter")
	for _, body := range []string{refused, filtered} {
		// No fallback configured: a clear error, the findings stand.
		f := newFake(t, reply{200, body, nil})
		_, err := openaiAt(t, f, presetCases[0]).Complete(context.Background(), "s", "u")
		if err == nil || !strings.Contains(err.Error(), "declined to summarize") || !strings.Contains(err.Error(), "findings are unaffected") || len(f.reqs) != 1 {
			t.Errorf("no fallback: err=%v calls=%d", err, len(f.reqs))
		}

		// Fallback configured: tried once.
		f = newFake(t, reply{200, body, nil}, reply{200, chatBody("m-2", "ok [E1]", "stop"), nil})
		p := openaiAt(t, f, presetCases[0])
		p.Fallback = "m-2"
		c, err := p.Complete(context.Background(), "s", "u")
		if err != nil || len(f.reqs) != 2 || f.reqs[1]["model"] != "m-2" || c.Model != "m-2" || !strings.Contains(c.Note, "answered by fallback m-2") {
			t.Errorf("fallback: err=%v calls=%d completion=%+v", err, len(f.reqs), c)
		}

		// Both refuse.
		f = newFake(t, reply{200, body, nil})
		p = openaiAt(t, f, presetCases[0])
		p.Fallback = "m-2"
		if _, err := p.Complete(context.Background(), "s", "u"); err == nil || !strings.Contains(err.Error(), "both declined") || len(f.reqs) != 2 {
			t.Errorf("both refuse: err=%v calls=%d", err, len(f.reqs))
		}
	}
}

// TestAzureFallbackIsAnotherDeployment: on Azure the model is the
// deployment in the path, so the fallback call changes the path.
func TestAzureFallbackIsAnotherDeployment(t *testing.T) {
	f := newFake(t, reply{200, chatBody("m-1", "", "content_filter"), nil}, reply{200, chatBody("m-2", "ok", "stop"), nil})
	p := openaiAt(t, f, presetCases[3])
	p.Fallback = "m-2"
	if _, err := p.Complete(context.Background(), "s", "u"); err != nil {
		t.Fatal(err)
	}
	if f.urls[1] != "/openai/deployments/m-2/chat/completions?api-version=2024-10-21" {
		t.Fatalf("fallback URL %s", f.urls[1])
	}
}

func TestOpenAIAnswerEdgeCases(t *testing.T) {
	c := presetCases[2] // ollama
	for _, tc := range []struct {
		body, wantText, wantErr string
	}{
		{chatBody("m-1", "<think>\nlet me see\n</think>\n\nmysql is down [E1].", "stop"), "mysql is down [E1].", ""},
		{chatBody("m-1", "half an answer", "length"), "half an answer\n\n_(summary truncated at max_tokens)_", ""},
		{chatBody("m-1", "", "length"), "", "hit max_tokens"},
		{chatBody("m-1", "  ", "stop"), "", "no text"},
		{`{"model":"m-1","choices":[]}`, "", "no choices"},
		{chatBody("", "ok", "stop"), "ok", ""}, // no model in the answer: the requested one
	} {
		f := newFake(t, reply{200, tc.body, nil})
		got, err := openaiAt(t, f, c).Complete(context.Background(), "s", "u")
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("%s: err=%v", tc.body, err)
			}
			continue
		}
		if err != nil || got.Text != tc.wantText || got.Model != "m-1" {
			t.Errorf("%s: got %+v err=%v", tc.body, got, err)
		}
	}
}

// TestOpenAICitationCheck: the same citation check runs on every provider.
func TestOpenAICitationCheck(t *testing.T) {
	f := newFake(t, reply{200, chatBody("m-1", "mysql is down [E1, E9].", "stop"), nil})
	_, note, err := Summarize(context.Background(), openaiAt(t, f, presetCases[0]), sampleReport(), config.Mask{})
	if err != nil || !strings.Contains(note, "cites evidence that does not exist (E9)") {
		t.Fatalf("note %q err %v", note, err)
	}
}
