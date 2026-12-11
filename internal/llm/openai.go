package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// OpenAI-compatible Chat Completions (POST <base>/chat/completions), the
// API that OpenAI, Azure OpenAI, OpenRouter, Gemini, Groq, Ollama, vLLM,
// LM Studio and llama.cpp all speak. A preset only sets defaults.

const defaultAzureAPIVersion = "2024-10-21"

// Preset is the defaults for one OpenAI-compatible service.
type Preset struct {
	Name    string
	BaseURL string // default base URL; empty: the user must set one (azure)
	// KeyEnv is the only variable the key is read from. A cloud preset has
	// its own, so a key meant for one company is never sent to another.
	// Empty: no key is sent (ollama).
	KeyEnv string
	// KeyRequired: refuse to call without a key. For "openai" only when
	// base_url is still api.openai.com (a self-hosted server needs none).
	KeyRequired bool
	Azure       bool   // api-key header, api-version, deployment in the path
	ModelHint   string // example for the "no model" error
}

// Presets are the OpenAI-compatible providers onduty knows.
var Presets = map[string]Preset{
	"openai":     {Name: "openai", BaseURL: "https://api.openai.com/v1", KeyEnv: "OPENAI_API_KEY", KeyRequired: true, ModelHint: "gpt-5-mini"},
	"ollama":     {Name: "ollama", BaseURL: "http://localhost:11434/v1", ModelHint: "qwen2.5:7b, see `ollama list`"},
	"azure":      {Name: "azure", KeyEnv: "AZURE_OPENAI_API_KEY", KeyRequired: true, Azure: true, ModelHint: "your deployment name"},
	"openrouter": {Name: "openrouter", BaseURL: "https://openrouter.ai/api/v1", KeyEnv: "OPENROUTER_API_KEY", KeyRequired: true, ModelHint: "openai/gpt-5-mini"},
	"gemini":     {Name: "gemini", BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", KeyEnv: "GEMINI_API_KEY", KeyRequired: true, ModelHint: "a gemini-*-flash model"},
	"groq":       {Name: "groq", BaseURL: "https://api.groq.com/openai/v1", KeyEnv: "GROQ_API_KEY", KeyRequired: true, ModelHint: "openai/gpt-oss-120b"},
}

// ProviderNames lists every provider, anthropic first.
func ProviderNames() []string {
	names := make([]string, 0, len(Presets))
	for n := range Presets {
		names = append(names, n)
	}
	sort.Strings(names)
	return append([]string{"anthropic"}, names...)
}

// OpenAI calls an OpenAI-compatible Chat Completions endpoint.
type OpenAI struct {
	name      string
	model     string
	apiKey    string
	keyEnv    string
	azure     bool
	maxTokens int
	// URL is the full chat/completions URL, query included.
	URL        string
	Fallback   string // model to try once after a refusal (llm.fallback_model)
	HTTP       *http.Client
	MaxRetries int
	Sleep      func(ctx context.Context, d time.Duration) error
}

// NewOpenAI builds the provider for preset p. base and apiVersion may be
// empty (preset defaults); model is required.
func NewOpenAI(p Preset, base, model, apiKey, apiVersion string, maxTokens int) (*OpenAI, error) {
	if base == "" {
		base = p.BaseURL
	}
	if base == "" {
		return nil, fmt.Errorf("%s needs a base URL: pass --base-url https://<resource>.openai.azure.com or set llm.base_url", p.Name)
	}
	if model == "" {
		return nil, fmt.Errorf("%s needs a model: pass --model (for example %s; model names change, check the provider's list) or set llm.model", p.Name, p.ModelHint)
	}
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%s: base URL %q is not an http(s) URL", p.Name, base)
	}
	if maxTokens <= 0 {
		maxTokens = 16000
	}
	o := &OpenAI{
		name: p.Name, model: model, apiKey: apiKey, keyEnv: p.KeyEnv, azure: p.Azure, maxTokens: maxTokens,
		HTTP: &http.Client{Timeout: 3 * time.Minute}, MaxRetries: 2, Sleep: sleepCtx,
	}
	switch {
	case p.Azure && strings.HasSuffix(u.Path, "/openai/v1"):
		// Azure's v1 API: OpenAI's shape, model (deployment) in the body.
		u.Path += "/chat/completions"
	case p.Azure:
		if !strings.Contains(u.Path, "/openai/deployments/") {
			u.Path += "/openai/deployments/" + url.PathEscape(model)
		}
		u.Path += "/chat/completions"
		if apiVersion == "" {
			apiVersion = defaultAzureAPIVersion
		}
		q := u.Query()
		q.Set("api-version", apiVersion)
		u.RawQuery = q.Encode()
	default:
		u.Path += "/chat/completions"
	}
	o.URL = u.String()
	return o, nil
}

// Name implements Provider.
func (o *OpenAI) Name() string { return o.name }

// Model implements Provider.
func (o *OpenAI) Model() string { return o.model }

// Endpoint implements Provider.
func (o *OpenAI) Endpoint() string { return o.URL }

type chatRequest struct {
	Model               string        `json:"model"`
	Messages            []chatMessage `json:"messages"`
	MaxTokens           int           `json:"max_tokens,omitempty"`
	MaxCompletionTokens int           `json:"max_completion_tokens,omitempty"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
			Refusal string `json:"refusal"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
}

// usesMaxCompletionTokens: OpenAI's own API and Azure reject max_tokens for
// reasoning models; most other servers know only max_tokens.
func (o *OpenAI) usesMaxCompletionTokens() bool {
	if o.azure {
		return true
	}
	u, err := url.Parse(o.URL)
	return err == nil && u.Hostname() == "api.openai.com"
}

// refusal says why the answer is a refusal, or "" if it is not one.
func (r *chatResponse) refusal() string {
	if len(r.Choices) == 0 {
		return ""
	}
	c := r.Choices[0]
	switch {
	case c.Message.Refusal != "":
		return "refused: " + truncate(c.Message.Refusal, 120)
	case c.FinishReason == "content_filter":
		return "content_filter"
	}
	return ""
}

// Complete implements Provider. A refusal is retried once on the fallback
// model, when one is configured.
func (o *OpenAI) Complete(ctx context.Context, system, user string) (Completion, error) {
	resp, err := o.call(ctx, o.model, system, user)
	if err != nil {
		return Completion{}, err
	}
	note := ""
	if why := resp.refusal(); why != "" {
		if o.Fallback == "" {
			return Completion{}, fmt.Errorf("%s declined to summarize (%s) and has no fallback model (llm.fallback_model); the playbook findings are unaffected", o.model, why)
		}
		if resp, err = o.call(ctx, o.Fallback, system, user); err != nil {
			return Completion{}, fmt.Errorf("%s declined (%s); fallback %s failed: %w", o.model, why, o.Fallback, err)
		}
		if why2 := resp.refusal(); why2 != "" {
			return Completion{}, fmt.Errorf("%s and fallback %s both declined to summarize (%s); the playbook findings are unaffected", o.model, o.Fallback, why2)
		}
		note = fmt.Sprintf("%s declined (%s); answered by fallback %s.", o.model, why, o.Fallback)
	}
	if len(resp.Choices) == 0 {
		return Completion{}, fmt.Errorf("%s: the answer has no choices", o.name)
	}
	c := resp.Choices[0]
	text := stripThinking(c.Message.Content)
	if c.FinishReason == "length" {
		if text == "" {
			return Completion{}, fmt.Errorf("the model hit max_tokens (%d) before answering; raise llm.max_tokens", o.maxTokens)
		}
		text += "\n\n_(summary truncated at max_tokens)_"
	}
	if text == "" {
		return Completion{}, errors.New("the model returned no text")
	}
	model := resp.Model
	if model == "" {
		model = o.model
	}
	return Completion{Text: text, Model: model, Note: note}, nil
}

// Local reasoning models (qwen3, deepseek-r1) may put their reasoning in
// the answer between <think> tags.
var thinkRe = regexp.MustCompile(`(?s)^\s*<think>.*?</think>`)

func stripThinking(s string) string {
	return strings.TrimSpace(thinkRe.ReplaceAllString(s, ""))
}

func (o *OpenAI) call(ctx context.Context, model, system, user string) (*chatResponse, error) {
	req := chatRequest{
		Model: model,
		Messages: []chatMessage{
			{Role: "system", Content: system},
			{Role: "user", Content: user},
		},
	}
	if o.usesMaxCompletionTokens() {
		req.MaxCompletionTokens = o.maxTokens
	} else {
		req.MaxTokens = o.maxTokens
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	hdr := http.Header{}
	switch {
	case o.apiKey == "":
	case o.azure:
		hdr.Set("api-key", o.apiKey)
	default:
		hdr.Set("authorization", "Bearer "+o.apiKey)
	}
	url := o.URL
	if o.azure && model != o.model && strings.Contains(url, "/openai/deployments/") {
		// The fallback is another deployment.
		url = strings.Replace(url, "/deployments/"+pathEscape(o.model)+"/", "/deployments/"+pathEscape(model)+"/", 1)
	}
	var cr chatResponse
	err = withRetry(ctx, o.MaxRetries, o.Sleep, func() (time.Duration, error) {
		raw, wait, err := postJSON(ctx, o.HTTP, url, hdr, body, o.name, o.keyEnv)
		if err != nil {
			return wait, err
		}
		cr = chatResponse{}
		if err := json.Unmarshal(raw, &cr); err != nil {
			return 0, fmt.Errorf("%s: bad response JSON: %w", o.name, err)
		}
		return 0, nil
	})
	if err != nil {
		return nil, err
	}
	return &cr, nil
}

func pathEscape(s string) string { return url.PathEscape(s) }
