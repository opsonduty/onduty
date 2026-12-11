package llm

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/opsonduty/onduty/internal/config"
)

func TestLocality(t *testing.T) {
	saved := proxyFor
	defer func() { proxyFor = saved }()
	proxyFor = func(*http.Request) (*url.URL, error) { return nil, nil }

	local := []string{
		"http://localhost:11434/v1", "http://LOCALHOST/v1", "http://127.0.0.1:8080/v1", "http://127.9.9.9/v1",
		"http://[::1]:11434/v1", "http://10.0.0.5:8000/v1", "https://172.16.0.1/v1", "http://172.31.255.254/v1",
		"http://192.168.1.20:1234/v1", "http://[fc00::1]/v1", "http://[fd12:3456::7]:8000/v1",
	}
	for _, u := range local {
		host := strings.SplitN(strings.SplitN(u, "//", 2)[1], "/", 2)[0]
		if got, want := Locality(u), "LLM: local model at "+host+", nothing left your network."; got != want {
			t.Errorf("%s: %q, want %q", u, got, want)
		}
	}
	// Public addresses, and hostnames (never resolved: the claim must not
	// rest on DNS), are not claimed local.
	for _, u := range []string{
		"https://api.openai.com/v1", "http://172.32.0.1/v1", "http://11.0.0.1/v1", "http://8.8.8.8/v1",
		"http://[2001:db8::1]/v1", "http://gpu-box.lan:11434/v1", "http://localhost.evil.example/v1", "http://169.254.169.254/v1", "::not a url",
	} {
		if got := Locality(u); got != "" {
			t.Errorf("%s claimed local: %q", u, got)
		}
	}

	// Through a proxy the request is not local: say who sees it.
	proxyFor = func(*http.Request) (*url.URL, error) { return url.Parse("http://proxy.corp:3128") }
	if got := Locality("http://10.0.0.5:8000/v1"); got != "LLM: model at 10.0.0.5:8000 reached through proxy proxy.corp:3128, which sees the masked report." {
		t.Errorf("proxied: %q", got)
	}
}

func TestSummaryNoteSaysLocal(t *testing.T) {
	saved := proxyFor
	defer func() { proxyFor = saved }()
	proxyFor = func(*http.Request) (*url.URL, error) { return nil, nil }

	f := newFake(t, reply{200, chatBody("m-1", "ok [E1]", "stop"), nil}) // httptest listens on 127.0.0.1
	p, err := New(config.LLM{Provider: "ollama", Model: "m-1", BaseURL: f.srv.URL + "/v1"}, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	_, note, err := Summarize(context.Background(), p, sampleReport(), config.Mask{})
	host := strings.TrimPrefix(f.srv.URL, "http://")
	if err != nil || !strings.HasPrefix(note, "LLM: local model at "+host+", nothing left your network. Masked before sending") {
		t.Fatalf("note %q err %v", note, err)
	}

	// A cloud endpoint gets no such line.
	f = newFake(t, reply{200, chatBody("m-1", "ok [E1]", "stop"), nil})
	o := openaiAt(t, f, presetCases[0])
	o.URL = "https://api.openai.com/v1/chat/completions"
	if loc := Locality(o.Endpoint()); loc != "" {
		t.Fatalf("cloud endpoint claimed local: %q", loc)
	}
}

func TestTimeout(t *testing.T) {
	for _, tc := range []struct {
		configured time.Duration
		endpoint   string
		want       time.Duration
	}{
		{0, "https://api.anthropic.com/v1/messages", DefaultTimeout},
		{0, "http://localhost:11434/v1/chat/completions", DefaultLocalTimeout},
		{0, "http://192.168.1.5:8000/v1/chat/completions", DefaultLocalTimeout},
		{90 * time.Second, "http://localhost:11434/v1/chat/completions", 90 * time.Second},
		{20 * time.Minute, "https://api.openai.com/v1/chat/completions", 20 * time.Minute},
	} {
		if got := Timeout(tc.configured, tc.endpoint); got != tc.want {
			t.Errorf("Timeout(%s, %s) = %s, want %s", tc.configured, tc.endpoint, got, tc.want)
		}
	}
}
