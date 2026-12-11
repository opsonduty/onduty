package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// TestModelFlag runs the real command against a fake API and checks which
// model is requested by default and with --model.
func TestModelFlag(t *testing.T) {
	var models []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var req struct{ Model string }
		_ = json.Unmarshal(b, &req)
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path %s", r.URL.Path)
		}
		models = append(models, req.Model)
		w.Header().Set("content-type", "application/json")
		_, _ = io.WriteString(w, `{"model":"`+req.Model+`","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`)
	}))
	defer srv.Close()
	t.Setenv("ANTHROPIC_API_KEY", "k")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ONDUTY_LLM_MODEL", "")
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)

	for _, args := range [][]string{{"diagnose", "-f", "json"}, {"diagnose", "-f", "json", "--model", "claude-opus-5-5"}} {
		root := newRootCmd()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), `"summary"`) {
			t.Fatalf("no summary in output for %v", args)
		}
	}
	if len(models) != 2 || models[0] != "claude-sonnet-5-5" || models[1] != "claude-opus-5-5" {
		t.Fatalf("models requested: %v", models)
	}
}

// TestOfflineImpliesNoLLM checks that --offline never calls the LLM, even
// with an API key set, and says so on stderr.
func TestOfflineImpliesNoLLM(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	t.Setenv("ANTHROPIC_API_KEY", "k")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)

	root := newRootCmd()
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs([]string{"diagnose", "-f", "json", "--offline"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("--offline called the LLM")
	}
	if !strings.Contains(errOut.String(), "--offline implies --no-llm") {
		t.Fatalf("no note on stderr: %q", errOut.String())
	}
	if !strings.Contains(out.String(), "--offline implies --no-llm") {
		t.Fatal("summary_note does not explain why there is no summary")
	}
}

// TestBrokenConfigStillReports: the config only configures the LLM; a
// malformed one must not cost the playbook report. With the LLM path it
// costs the summary (no call with guessed defaults), and says so.
func TestBrokenConfigStillReports(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer srv.Close()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("ANTHROPIC_API_KEY", "k")
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)
	if err := os.MkdirAll(dir+"/onduty", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/onduty/config.yaml", []byte("llm: claude\n  max_tokens: 16k\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"diagnose", "-f", "json", "--no-llm"}, {"diagnose", "-f", "json"}, {"diagnose", "-f", "json", "--config", dir + "/missing.yaml", "--no-llm"}} {
		root := newRootCmd()
		var out, errOut bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&errOut)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		var rep struct {
			Findings    []any  `json:"findings"`
			Collectors  []any  `json:"collectors"`
			SummaryNote string `json:"summary_note"`
		}
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil || len(rep.Collectors) == 0 {
			t.Fatalf("%v: no report: %v %q", args, err, out.String())
		}
		if len(args) == 3 && (!strings.Contains(rep.SummaryNote, "config") || !strings.Contains(errOut.String(), "config")) {
			t.Errorf("%v: config error not explained: note %q stderr %q", args, rep.SummaryNote, errOut.String())
		}
	}
	if called {
		t.Error("called the LLM with a config that did not load")
	}
}

// TestProviderFlags: --provider and --base-url pick an OpenAI-compatible
// server; the model configured for anthropic is not sent to it.
func TestProviderFlags(t *testing.T) {
	var paths, models []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var req struct{ Model string }
		_ = json.Unmarshal(b, &req)
		paths, models = append(paths, r.URL.Path), append(models, req.Model)
		w.Header().Set("content-type", "application/json")
		_, _ = io.WriteString(w, `{"model":"`+req.Model+`","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("ONDUTY_LLM_PROVIDER", "")
	t.Setenv("ONDUTY_LLM_MODEL", "")
	if err := os.MkdirAll(dir+"/onduty", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/onduty/config.yaml", []byte("llm:\n  provider: anthropic\n  model: claude-opus-5-5\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) string {
		root := newRootCmd()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs(append([]string{"diagnose", "-f", "json"}, args...))
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	// No model for ollama: the configured claude model is dropped, so no call.
	if out := run("--provider", "ollama", "--base-url", srv.URL+"/v1"); !strings.Contains(out, "needs a model") {
		t.Fatalf("expected a 'needs a model' note:\n%s", out)
	}
	out := run("--provider", "ollama", "--base-url", srv.URL+"/v1", "--model", "qwen2.5:3b")
	if !strings.Contains(out, "LLM: local model at "+strings.TrimPrefix(srv.URL, "http://")+", nothing left your network.") {
		t.Errorf("no local-model line in the report:\n%s", out)
	}
	// --offline blocks a local model too.
	if out := run("--provider", "ollama", "--base-url", srv.URL+"/v1", "--model", "qwen2.5:3b", "--offline"); !strings.Contains(out, "--offline implies --no-llm") {
		t.Errorf("--offline did not block the local model:\n%s", out)
	}
	if len(paths) != 1 || paths[0] != "/v1/chat/completions" || models[0] != "qwen2.5:3b" {
		t.Fatalf("paths %v models %v", paths, models)
	}
	// The environment variable picks the provider too.
	t.Setenv("ONDUTY_LLM_PROVIDER", "openai")
	t.Setenv("ONDUTY_LLM_BASE_URL", srv.URL+"/v1")
	run("--model", "local-model")
	if len(models) != 2 || models[1] != "local-model" {
		t.Fatalf("models %v", models)
	}
}
