// Package config loads onduty settings from ~/.config/onduty/config.yaml,
// overridden by environment variables. Secrets (API keys) come from the
// environment only and are never read from or written to the config file.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the full onduty configuration.
type Config struct {
	LLM  LLM  `yaml:"llm"`
	Mask Mask `yaml:"mask"`
}

// LLM selects and tunes the language-model provider. API keys are not here:
// the provider reads its own variable (ANTHROPIC_API_KEY, OPENAI_API_KEY,
// GROQ_API_KEY, ...) from the environment when it is built.
type LLM struct {
	// Provider: anthropic (default), openai (any OpenAI-compatible API),
	// or a preset of it: ollama, azure, openrouter, gemini, groq.
	Provider  string `yaml:"provider"`
	Model     string `yaml:"model"` // default: claude-sonnet-5-5 for anthropic; required for the others
	MaxTokens int    `yaml:"max_tokens"`
	// BaseURL: the provider's API root. Default per provider; for anthropic
	// also ANTHROPIC_BASE_URL (gateways/proxies). ONDUTY_LLM_BASE_URL overrides.
	BaseURL       string `yaml:"base_url"`
	APIVersion    string `yaml:"api_version"`    // azure only; default 2024-10-21
	FallbackModel string `yaml:"fallback_model"` // tried once after a refusal
	// Timeout for the summary, retries included, e.g. 5m. Default 3m, or
	// 10m for a local model (loopback or private address).
	Timeout time.Duration `yaml:"timeout"`
	APIKey  string        `yaml:"-"` // never from the file; set only by tests
}

// SetProvider switches provider. The model, base URL, API version and
// fallback set for another provider mean nothing to this one and are
// dropped: --provider ollama must not ask Ollama for claude-sonnet-5-5 or
// send the report to an Anthropic gateway.
func (l *LLM) SetProvider(p string) {
	norm := func(s string) string {
		if s == "" {
			return "anthropic"
		}
		return s
	}
	if norm(p) != norm(l.Provider) {
		l.Model, l.BaseURL, l.APIVersion, l.FallbackModel = "", "", "", ""
	}
	l.Provider = p
}

// Mask controls which kinds of data are masked before anything is sent to an LLM.
// Secrets (keys, tokens, passwords) are always masked and cannot be turned off.
type Mask struct {
	IPs    bool `yaml:"ips"`
	Emails bool `yaml:"emails"`
}

// Default returns the built-in configuration.
func Default() Config {
	return Config{
		LLM:  LLM{Provider: "anthropic", MaxTokens: 16000},
		Mask: Mask{IPs: true, Emails: true},
	}
}

// DefaultPath is ~/.config/onduty/config.yaml (honouring XDG_CONFIG_HOME).
func DefaultPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "onduty", "config.yaml")
}

// Load reads path (or DefaultPath when empty) and applies env overrides.
// A missing default config file is not an error; a missing explicit one is.
func Load(path string) (Config, error) {
	cfg := Default()
	explicit := path != ""
	if !explicit {
		path = DefaultPath()
	}
	if path != "" {
		b, err := os.ReadFile(path)
		switch {
		case err == nil:
			if err := yaml.Unmarshal(b, &cfg); err != nil {
				return cfg, fmt.Errorf("config %s: %w", path, err)
			}
		case errors.Is(err, fs.ErrNotExist) && !explicit:
		default:
			return cfg, fmt.Errorf("config: %w", err)
		}
	}
	applyEnv(&cfg, os.Getenv)
	return cfg, nil
}

func applyEnv(cfg *Config, getenv func(string) string) {
	if v := getenv("ONDUTY_LLM_PROVIDER"); v != "" {
		cfg.LLM.SetProvider(v)
	}
	if v := getenv("ONDUTY_LLM_MODEL"); v != "" {
		cfg.LLM.Model = v
	}
	if v, err := strconv.Atoi(getenv("ONDUTY_LLM_MAX_TOKENS")); err == nil && v > 0 {
		cfg.LLM.MaxTokens = v
	}
	if v, err := strconv.ParseBool(getenv("ONDUTY_MASK_IPS")); err == nil {
		cfg.Mask.IPs = v
	}
	if v, err := strconv.ParseBool(getenv("ONDUTY_MASK_EMAILS")); err == nil {
		cfg.Mask.Emails = v
	}
	if v, err := time.ParseDuration(getenv("ONDUTY_LLM_TIMEOUT")); err == nil && v > 0 {
		cfg.LLM.Timeout = v
	}
	if v := getenv("ONDUTY_LLM_BASE_URL"); v != "" {
		cfg.LLM.BaseURL = v
	} else if v := getenv("ANTHROPIC_BASE_URL"); v != "" && (cfg.LLM.Provider == "" || cfg.LLM.Provider == "anthropic") {
		cfg.LLM.BaseURL = v
	}
}
