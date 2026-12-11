package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadMissingDefaultIsFine(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LLM.Provider != "anthropic" || cfg.LLM.Model != "" || cfg.LLM.MaxTokens != 16000 || !cfg.Mask.IPs {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadMissingExplicitFails(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "nope.yaml")); err == nil {
		t.Fatal("expected error for missing explicit config")
	}
}

func TestFileThenEnv(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("llm:\n  model: from-file\nmask:\n  ips: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ONDUTY_LLM_MODEL", "from-env")
	t.Setenv("ANTHROPIC_API_KEY", "sk-test")
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LLM.Model != "from-env" {
		t.Errorf("env should override file, got %q", cfg.LLM.Model)
	}
	if cfg.Mask.IPs {
		t.Error("file should disable IP masking")
	}
	if cfg.LLM.APIKey != "" {
		t.Error("the config never holds the API key: the provider reads its own variable")
	}
}

func TestAPIKeyNotReadFromFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("llm:\n  apikey: leaked\n  api_key: leaked\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTHROPIC_API_KEY", "")
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LLM.APIKey != "" {
		t.Fatal("API key must not be read from the config file")
	}
}

func TestProviderSwitchDropsTheOtherProvidersSettings(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("llm:\n  provider: anthropic\n  model: claude-opus-5-5\n  base_url: https://gw.example\n  max_tokens: 9000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ONDUTY_LLM_PROVIDER", "ollama")
	t.Setenv("ANTHROPIC_BASE_URL", "https://other-gw.example")
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LLM.Provider != "ollama" || cfg.LLM.Model != "" || cfg.LLM.BaseURL != "" || cfg.LLM.MaxTokens != 9000 {
		t.Fatalf("after switching to ollama: %+v", cfg.LLM)
	}

	// Same provider: nothing dropped.
	l := LLM{Provider: "openai", Model: "m", BaseURL: "http://x"}
	l.SetProvider("openai")
	if l.Model != "m" || l.BaseURL != "http://x" {
		t.Fatalf("same provider dropped settings: %+v", l)
	}
}

func TestBaseURLEnv(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ONDUTY_LLM_PROVIDER", "openai")
	t.Setenv("ANTHROPIC_BASE_URL", "https://gw.example")
	cfg, _ := Load("")
	if cfg.LLM.BaseURL != "" {
		t.Errorf("ANTHROPIC_BASE_URL applied to openai: %q", cfg.LLM.BaseURL)
	}
	t.Setenv("ONDUTY_LLM_BASE_URL", "http://127.0.0.1:8000/v1")
	cfg, _ = Load("")
	if cfg.LLM.BaseURL != "http://127.0.0.1:8000/v1" {
		t.Errorf("ONDUTY_LLM_BASE_URL: %q", cfg.LLM.BaseURL)
	}
}

func TestTimeoutFromFileAndEnv(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("llm:\n  timeout: 5m\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil || cfg.LLM.Timeout != 5*time.Minute {
		t.Fatalf("file: %v %v", cfg.LLM.Timeout, err)
	}
	t.Setenv("ONDUTY_LLM_TIMEOUT", "90s")
	if cfg, _ = Load(p); cfg.LLM.Timeout != 90*time.Second {
		t.Fatalf("env: %v", cfg.LLM.Timeout)
	}
}
