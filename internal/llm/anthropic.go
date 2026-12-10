package llm

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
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
	BaseURL    string // for tests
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
		BaseURL: anthropicURL, HTTP: &http.Client{Timeout: 3 * time.Minute},
		MaxRetries: 2, Sleep: sleepCtx,
	}
}

// Name implements Provider.
func (a *Anthropic) Name() string { return "anthropic" }

// Model implements Provider.
func (a *Anthropic) Model() string { return a.model }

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

type apiErrorBody struct {
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// APIError is a non-2xx answer from the API.
type APIError struct {
	Status  int
	Type    string
	Message string
}

func (e *APIError) Error() string {
	switch e.Status {
	case 401:
		return "anthropic: invalid API key (check ANTHROPIC_API_KEY)"
	case 403:
		return "anthropic: this API key may not use this model"
	case 404:
		return "anthropic: model not found (check --model / llm.model)"
	case 429:
		return "anthropic: rate limited, try again shortly"
	case 529:
		return "anthropic: API overloaded, try again shortly"
	}
	return fmt.Sprintf("anthropic: HTTP %d %s: %s", e.Status, e.Type, e.Message)
}

func retryable(status int) bool {
	return status == 429 || status == 529 || status >= 500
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
		fb, ok := fallbackModel[a.model]
		if !ok {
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
	var lastErr error
	for attempt := 0; attempt <= a.MaxRetries; attempt++ {
		resp, wait, err := a.once(ctx, body)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		var apiErr *APIError
		transient := errors.As(err, &apiErr) && retryable(apiErr.Status) ||
			!errors.As(err, &apiErr) && ctx.Err() == nil && !isCertError(err) // network error
		if !transient || attempt == a.MaxRetries {
			break
		}
		if wait == 0 {
			wait = time.Duration(1<<attempt) * time.Second
		}
		if err := a.Sleep(ctx, min(wait, 20*time.Second)); err != nil {
			return nil, err
		}
	}
	return nil, lastErr
}

func (a *Anthropic) once(ctx context.Context, body []byte) (*msgResponse, time.Duration, error) {
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.BaseURL, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	hreq.Header.Set("x-api-key", a.apiKey)
	hreq.Header.Set("anthropic-version", anthropicVersion)
	hreq.Header.Set("content-type", "application/json")
	hreq.Header.Set("user-agent", "onduty")

	hresp, err := a.HTTP.Do(hreq)
	if err != nil {
		return nil, 0, fmt.Errorf("anthropic: %w", err)
	}
	defer hresp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(hresp.Body, 8<<20))
	if err != nil {
		return nil, 0, fmt.Errorf("anthropic: reading response: %w", err)
	}
	if hresp.StatusCode/100 != 2 {
		var eb apiErrorBody
		_ = json.Unmarshal(raw, &eb)
		var wait time.Duration
		if s, err := strconv.Atoi(hresp.Header.Get("retry-after")); err == nil && s > 0 {
			wait = time.Duration(s) * time.Second
		}
		return nil, wait, &APIError{Status: hresp.StatusCode, Type: eb.Error.Type, Message: eb.Error.Message}
	}
	var mr msgResponse
	if err := json.Unmarshal(raw, &mr); err != nil {
		return nil, 0, fmt.Errorf("anthropic: bad response JSON: %w", err)
	}
	return &mr, 0, nil
}

// isCertError reports TLS certificate failures: retrying cannot fix them.
func isCertError(err error) bool {
	var verr *tls.CertificateVerificationError
	var uerr x509.UnknownAuthorityError
	var herr x509.HostnameError
	var cerr x509.CertificateInvalidError
	return errors.As(err, &verr) || errors.As(err, &uerr) || errors.As(err, &herr) || errors.As(err, &cerr)
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
