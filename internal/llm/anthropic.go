package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Anthropic Messages API, called with net/http (no SDK: keeps the binary small).
const (
	DefaultAnthropicModel = "claude-sonnet-5-5"
	anthropicURL          = "https://api.anthropic.com/v1/messages"
	anthropicVersion      = "2026-10-21"
)

// fallbackModel is tried once when a model stops with a refusal (safety
// classifiers can misfire on log text that looks like an attack).
var fallbackModel = map[string]string{
	"claude-sonnet-5-5": "claude-sonnet-5",
	"claude-opus-5-5":   "claude-opus-4-8",
	"claude-opus-5":     "claude-opus-4-8",
	"claude-fable-5-2":  "claude-opus-4-8",
	"claude-fable-5-1":  "claude-opus-4-8",
}

// Models that accept output_config.effort.
var effortModels = map[string]bool{
	"claude-sonnet-5-5": true, "claude-sonnet-5": true, "claude-opus-5-5": true, "claude-opus-5": true,
	"claude-opus-4-8": true, "claude-opus-4-7": true, "claude-fable-5-2": true, "claude-fable-5-1": true,
	"claude-haiku-5-5": true,
}

// Anthropic calls the Claude Messages API.
type Anthropic struct {
	apiKey     string
	model      string
	maxTokens  int
	BaseURL    string // full Messages URL; a gateway or a test server
	Fallback   string // model to try once after a refusal; default from fallbackModel
	HTTP       *http.Client
	MaxRetries int
	Sleep      func(ctx context.Context, d time.Duration) error
}

// NewAnthropic returns a provider with safe defaults.
func NewAnthropic(apiKey, model string, maxTokens int) *Anthropic {
	if model == "" {
		model = DefaultAnthropicModel
	}
	if maxTokens <= 0 {
		maxTokens = 16000
	}
	return &Anthropic{
		apiKey: apiKey, model: model, maxTokens: maxTokens,
		BaseURL: anthropicURL, HTTP: &http.Client{}, /* the caller's context sets the deadline */
		MaxRetries: 2, Sleep: sleepCtx,
	}
}

// Name implements Provider.
func (a *Anthropic) Name() string { return "anthropic" }

// Model implements Provider.
func (a *Anthropic) Model() string { return a.model }

// Endpoint implements Provider.
func (a *Anthropic) Endpoint() string { return a.BaseURL }

type msgRequest struct {
	Model        string        `json:"model"`
	MaxTokens    int           `json:"max_tokens"`
	System       string        `json:"system,omitempty"`
	Messages     []msgParam    `json:"messages"`
	OutputConfig *outputConfig `json:"output_config,omitempty"`
}

type msgParam struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type outputConfig struct {
	Effort string `json:"effort,omitempty"`
}

type msgResponse struct {
	Model   string `json:"model"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StopReason  string `json:"stop_reason"`
	StopDetails *struct {
		Category    string `json:"category"`
		Explanation string `json:"explanation"`
	} `json:"stop_details"`
}

// Complete implements Provider. A refusal is retried once on the fallback model.
func (a *Anthropic) Complete(ctx context.Context, system, user string) (Completion, error) {
	resp, err := a.call(ctx, a.model, system, user)
	if err != nil {
		return Completion{}, err
	}
	note := ""
	if resp.StopReason == "refusal" {
		category := refusalCategory(resp)
		fb := a.Fallback
		if fb == "" {
			fb = fallbackModel[a.model]
		}
		if fb == "" {
			return Completion{}, fmt.Errorf("%s declined to summarize (%s) and has no fallback model; the playbook findings are unaffected", a.model, category)
		}
		if resp, err = a.call(ctx, fb, system, user); err != nil {
			return Completion{}, fmt.Errorf("%s declined (%s); fallback %s failed: %w", a.model, category, fb, err)
		}
		if resp.StopReason == "refusal" {
			return Completion{}, fmt.Errorf("%s and fallback %s both declined to summarize (%s); the playbook findings are unaffected", a.model, fb, refusalCategory(resp))
		}
		note = fmt.Sprintf("%s declined (%s); answered by fallback %s.", a.model, category, fb)
	}

	var b strings.Builder
	for _, c := range resp.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	text := strings.TrimSpace(b.String())
	if resp.StopReason == "max_tokens" {
		if text == "" {
			return Completion{}, fmt.Errorf("the model hit max_tokens (%d) before answering; raise llm.max_tokens", a.maxTokens)
		}
		text += "\n\n_(summary truncated at max_tokens)_"
	}
	if text == "" {
		return Completion{}, errors.New("the model returned no text")
	}
	model := resp.Model
	if model == "" {
		model = a.model
	}
	return Completion{Text: text, Model: model, Note: note}, nil
}

func refusalCategory(r *msgResponse) string {
	if r.StopDetails != nil && r.StopDetails.Category != "" {
		return r.StopDetails.Category
	}
	return "no category given"
}

// call sends one request, retrying transient failures with backoff.
func (a *Anthropic) call(ctx context.Context, model, system, user string) (*msgResponse, error) {
	req := msgRequest{
		Model: model, MaxTokens: a.maxTokens, System: system,
		Messages: []msgParam{{Role: "user", Content: user}},
	}
	if effortModels[model] {
		// Explaining a handful of findings does not need deep reasoning.
		req.OutputConfig = &outputConfig{Effort: "medium"}
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	hdr := http.Header{}
	hdr.Set("x-api-key", a.apiKey)
	hdr.Set("anthropic-version", anthropicVersion)
	var mr msgResponse
	err = withRetry(ctx, a.MaxRetries, a.Sleep, func() (time.Duration, error) {
		raw, wait, err := postJSON(ctx, a.HTTP, a.BaseURL, hdr, body, "anthropic", "ANTHROPIC_API_KEY")
		if err != nil {
			return wait, err
		}
		if err := json.Unmarshal(raw, &mr); err != nil {
			return 0, fmt.Errorf("anthropic: bad response JSON: %w", err)
		}
		return 0, nil
	})
	if err != nil {
		return nil, err
	}
	return &mr, nil
}
