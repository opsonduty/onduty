package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMissingDefaultIsFine(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LLM.Provider != "anthropic" || cfg.LLM.Model != "claude-sonnet-5-5" || !cfg.Mask.IPs {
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
	if cfg.LLM.APIKey != "sk-test" {
		t.Error("API key should come from env")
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
