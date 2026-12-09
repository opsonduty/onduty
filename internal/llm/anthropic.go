package llm

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// DefaultAnthropicModel is used when the config names no model.
const DefaultAnthropicModel = "claude-opus-5-5"

// Models that accept output_config.effort and the server-side refusal fallback.
var anthropicCurrent = map[string]bool{
	"claude-opus-5-5": true, "claude-opus-5": true, "claude-sonnet-5-5": true,
	"claude-fable-5-2": true, "claude-fable-5-1": true,
}

// Anthropic calls the Claude Messages API.
type Anthropic struct {
	client    anthropic.Client
	model     string
	maxTokens int64
}

// NewAnthropic returns a provider. Extra options are for tests (base URL).
func NewAnthropic(apiKey, model string, maxTokens int, opts ...option.RequestOption) *Anthropic {
	if model == "" {
		model = DefaultAnthropicModel
	}
	if maxTokens <= 0 {
		maxTokens = 16000
	}
	opts = append([]option.RequestOption{option.WithAPIKey(apiKey)}, opts...)
	return &Anthropic{client: anthropic.NewClient(opts...), model: model, maxTokens: int64(maxTokens)}
}

// Name implements Provider.
func (a *Anthropic) Name() string { return "anthropic" }

// Model implements Provider.
func (a *Anthropic) Model() string { return a.model }

// Complete implements Provider.
func (a *Anthropic) Complete(ctx context.Context, system, user string) (string, error) {
	params := anthropic.BetaMessageNewParams{
		Model:     a.model,
		MaxTokens: a.maxTokens,
		System:    []anthropic.BetaTextBlockParam{{Text: system}},
		Messages: []anthropic.BetaMessageParam{
			anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(user)),
		},
	}
	if anthropicCurrent[a.model] {
		// Explaining a handful of findings does not need deep reasoning.
		params.OutputConfig = anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffortMedium}
		// If a safety classifier declines (e.g. log text that looks like an
		// attack), let the API re-serve the request on a fallback model.
		params.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
		params.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
	}

	msg, err := a.client.Beta.Messages.New(ctx, params)
	if err != nil {
		return "", describeError(err)
	}
	var b strings.Builder
	for _, block := range msg.Content {
		if t, ok := block.AsAny().(anthropic.BetaTextBlock); ok {
			b.WriteString(t.Text)
		}
	}
	text := strings.TrimSpace(b.String())
	switch msg.StopReason {
	case anthropic.BetaStopReasonRefusal:
		return "", fmt.Errorf("the model declined to summarize (%s); the playbook findings above are unaffected", msg.StopDetails.Category)
	case anthropic.BetaStopReasonMaxTokens:
		if text == "" {
			return "", fmt.Errorf("the model hit max_tokens (%d) before answering; raise llm.max_tokens", a.maxTokens)
		}
		text += "\n\n_(summary truncated at max_tokens)_"
	}
	if text == "" {
		return "", errors.New("the model returned no text")
	}
	return text, nil
}

func describeError(err error) error {
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case 401:
			return errors.New("anthropic: invalid API key (check ANTHROPIC_API_KEY)")
		case 403:
			return errors.New("anthropic: this API key may not use this model")
		case 404:
			return errors.New("anthropic: model not found (check llm.model)")
		case 429:
			return errors.New("anthropic: rate limited, try again shortly")
		case 529:
			return errors.New("anthropic: API overloaded, try again shortly")
		}
		return fmt.Errorf("anthropic: HTTP %d: %w", apiErr.StatusCode, err)
	}
	return fmt.Errorf("anthropic: %w", err)
}
