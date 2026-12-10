package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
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
