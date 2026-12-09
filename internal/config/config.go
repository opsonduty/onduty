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

	"gopkg.in/yaml.v3"
)

// Config is the full onduty configuration.
type Config struct {
	LLM  LLM  `yaml:"llm"`
	Mask Mask `yaml:"mask"`
}

// LLM selects and tunes the language-model provider.
type LLM struct {
	Provider  string `yaml:"provider"` // anthropic (default); openai and ollama later
	Model     string `yaml:"model"`
	MaxTokens int    `yaml:"max_tokens"`
	APIKey    string `yaml:"-"`        // env only: ANTHROPIC_API_KEY
	BaseURL   string `yaml:"base_url"` // or ANTHROPIC_BASE_URL; default https://api.anthropic.com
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
		LLM:  LLM{Provider: "anthropic", Model: "claude-sonnet-5-5", MaxTokens: 16000},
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
		cfg.LLM.Provider = v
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
	cfg.LLM.APIKey = getenv("ANTHROPIC_API_KEY")
	if v := getenv("ANTHROPIC_BASE_URL"); v != "" {
		cfg.LLM.BaseURL = v
	}
}
