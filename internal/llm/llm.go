// Package llm turns a playbook report into a short, evidence-cited
// explanation. Providers are pluggable; everything sent to a provider is
// built by BuildPrompt and masked first.
package llm

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/opsonduty/onduty/internal/config"
	"github.com/opsonduty/onduty/internal/mask"
	"github.com/opsonduty/onduty/internal/report"
)

// Provider is an LLM backend.
type Provider interface {
	Name() string
	Model() string
	// Endpoint is the URL the masked report is sent to.
	Endpoint() string
	// Complete sends one system + user prompt and returns the answer.
	Complete(ctx context.Context, system, user string) (Completion, error)
}

// Completion is a provider's answer.
type Completion struct {
	Text  string
	Model string // the model that actually answered (may be a fallback)
	Note  string // e.g. "answered by fallback model"
}

// ErrNoCredentials means the provider is configured but has no API key.
var ErrNoCredentials = errors.New("no API key")

// New returns the provider selected in cfg. The API key is read from the
// environment (getenv), from the one variable that belongs to the provider;
// cfg.APIKey, when set, wins (tests).
func New(cfg config.LLM, getenv func(string) string) (Provider, error) {
	name := cfg.Provider
	if name == "" {
		name = "anthropic"
	}
	key := cfg.APIKey
	if name == "anthropic" {
		if key == "" {
			key = getenv("ANTHROPIC_API_KEY")
		}
		if key == "" {
			return nil, fmt.Errorf("%w: set ANTHROPIC_API_KEY (or run with --no-llm)", ErrNoCredentials)
		}
		a := NewAnthropic(key, cfg.Model, cfg.MaxTokens)
		a.Fallback = cfg.FallbackModel
		base := cfg.BaseURL
		if base == "" {
			base = getenv("ANTHROPIC_BASE_URL")
		}
		if base != "" {
			a.BaseURL = strings.TrimRight(base, "/") + "/v1/messages"
		}
		return a, nil
	}
	p, ok := Presets[name]
	if !ok {
		return nil, fmt.Errorf("unknown llm provider %q (%s)", name, strings.Join(ProviderNames(), ", "))
	}
	if key == "" && p.KeyEnv != "" {
		key = getenv(p.KeyEnv)
	}
	if key == "" && p.KeyRequired && (cfg.BaseURL == "" || cfg.BaseURL == p.BaseURL || p.Name != "openai") {
		return nil, fmt.Errorf("%w: set %s (or run with --no-llm)", ErrNoCredentials, p.KeyEnv)
	}
	o, err := NewOpenAI(p, cfg.BaseURL, cfg.Model, key, cfg.APIVersion, cfg.MaxTokens)
	if err != nil {
		return nil, err
	}
	o.Fallback = cfg.FallbackModel
	return o, nil
}

// SystemPrompt is the fixed instruction for every provider.
const SystemPrompt = `You are a senior Linux sysadmin on call. You receive the output of onduty, a
read-only diagnostic tool: findings produced by deterministic playbooks, each with
numbered evidence (E1, E2, ...) that is raw command output or file content.

Write a summary for the operator in exactly this structure, at most 200 words in total:

**Verdict:** one sentence: what is wrong overall, most urgent first.

**Root cause chain:**
- One line per link, cause before effect, for example
  "report job exceeds the 64M memory limit -> OOM killer kills nginx [E1, E2]".
  Write "(possibly)" on a link the evidence does not prove, and say in a few
  words what would confirm it. Unrelated problems get separate lines.

**Next steps:**
1. At most 3 steps, most useful first, commands in backticks.

Rules:
- Every factual claim cites the evidence it rests on, like [E2] or [E1, E3].
  Use only the evidence ids given. No evidence, no claim.
- "Limited visibility" items and collector notes have no evidence id: never cite
  an E-id for them. Mention a blind spot only if it changes the conclusion.
- Do not invent facts, versions, file names or numbers that are not in the input.
- Values like <IP_1>, <SECRET_2> are masked on purpose; refer to them as they are.
- For a step that changes the system (restart, delete, kill, edit config), say
  what to check first.
- If there are no findings, write only the verdict line (the checks that ran
  found nothing) and any blind spot that matters.
- No other sections, no preamble, no closing remarks.`

// MaxSummaryWords is the length the prompt asks for; well past it, the
// report says the summary ran long.
const MaxSummaryWords = 200

// Prompt is what will be sent, already masked.
type Prompt struct {
	System     string
	User       string
	MaskReport string // e.g. "2 IP, 1 SECRET"
}

// BuildPrompt renders the report as plain text and masks it. The hostname is
// replaced outright; secrets are always masked; IPs/emails per cfg.
// maxPromptPaths bounds the unreadable paths listed in the prompt.
const maxPromptPaths = 30

func BuildPrompt(r *report.Report, opts config.Mask) Prompt {
	var b strings.Builder
	fmt.Fprintf(&b, "Host: <HOST> · %s · kernel %s · up %s · %d CPUs\n", r.Host.OS, r.Host.Kernel, r.Host.Uptime, r.Host.CPUs)
	fmt.Fprintf(&b, "Playbooks run: %d. Findings: %d.\n\n", r.Playbooks, len(r.Findings))
	for i, f := range r.Findings {
		fmt.Fprintf(&b, "## Finding %d [%s] %s (%s)\n", i+1, f.Severity, f.Title, f.ID)
		fmt.Fprintf(&b, "What: %s\n", f.Summary)
		ds, more := report.ShownDetails(f.Details)
		for _, d := range ds {
			fmt.Fprintf(&b, "  - %s\n", d)
		}
		if more > 0 {
			fmt.Fprintf(&b, "  - ... and %d more like these\n", more)
		}
		if f.RootCause != "" {
			fmt.Fprintf(&b, "Playbook's likely cause: %s\n", f.RootCause)
		}
		for _, e := range f.Evidence {
			fmt.Fprintf(&b, "[%s] source: %s\n%s\n", e.ID, e.Source, indent(e.Excerpt))
		}
		b.WriteString("\n")
	}
	var notChecked []string
	for _, c := range r.Collectors {
		if c.Status != "ok" {
			notChecked = append(notChecked, fmt.Sprintf("%s (%s)", c.Name, c.Note))
		}
	}
	if len(notChecked) > 0 {
		fmt.Fprintf(&b, "Could not check: %s\n", strings.Join(notChecked, "; "))
	}
	if v := r.Visibility; v != nil {
		fmt.Fprintf(&b, "Limited visibility (onduty ran as %s, uid %d): the sources below could not be read, so absence of evidence there is not evidence of health. These limits have no evidence ids; do not cite an E-id for them.\n", v.User, v.UID)
		for _, l := range v.Limits {
			fmt.Fprintf(&b, "  - %s\n", l)
		}
		if n := len(v.Unreadable); n > 0 {
			ps := v.Unreadable
			if n > maxPromptPaths {
				ps = append(append([]string{}, ps[:maxPromptPaths]...), fmt.Sprintf("and %d more", n-maxPromptPaths))
			}
			fmt.Fprintf(&b, "  - permission denied: %s\n", strings.Join(ps, ", "))
		}
	}

	text := b.String()
	if h := r.Host.Hostname; h != "" && h != "<nil>" {
		text = strings.ReplaceAll(text, h, "<HOST>")
	}
	m := mask.New(mask.Options{IPs: opts.IPs, Emails: opts.Emails})
	return Prompt{System: SystemPrompt, User: m.Mask(text), MaskReport: m.Summary()}
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n    ")
}

var (
	citeRe = regexp.MustCompile(`\bE\d+\b`)
	// A citation group: [E1, E2] as asked, or (E1, E2) as small models
	// often write it. Text outside such groups is not read as a citation.
	citeGroupRe = regexp.MustCompile(`\[[^\]]*\]|\([^)]*\)`)
)

// UnknownCitations returns evidence ids cited in text that the report does not contain.
func UnknownCitations(text string, r *report.Report) []string {
	known := map[string]bool{}
	for _, f := range r.Findings {
		for _, e := range f.Evidence {
			known[e.ID] = true
		}
	}
	var bad []string
	seen := map[string]bool{}
	for _, br := range citeGroupRe.FindAllString(text, -1) {
		for _, m := range citeRe.FindAllString(br, -1) {
			if !known[m] && !seen[m] {
				seen[m] = true
				bad = append(bad, m)
			}
		}
	}
	return bad
}

// Summarize builds the masked prompt, calls p, and checks the citations.
func Summarize(ctx context.Context, p Provider, r *report.Report, opts config.Mask) (*report.Summary, string, error) {
	pr := BuildPrompt(r, opts)
	c, err := p.Complete(ctx, pr.System, pr.User)
	if err != nil {
		return nil, "", err
	}
	text := c.Text
	note := "Masked before sending: " + pr.MaskReport + "."
	if where := Locality(p.Endpoint()); where != "" {
		note = where + " " + note
	}
	if c.Note != "" {
		note += " " + c.Note
	}
	if n := len(strings.Fields(text)); n > MaxSummaryWords*13/10 {
		note += fmt.Sprintf(" The summary ran long (%d words, asked for at most %d).", n, MaxSummaryWords)
	}
	if bad := UnknownCitations(text, r); len(bad) > 0 {
		note += fmt.Sprintf(" Warning: the summary cites evidence that does not exist (%s); trust the findings, not those sentences.", strings.Join(bad, ", "))
	}
	return &report.Summary{Provider: p.Name(), Model: c.Model, Text: strings.TrimSpace(text)}, note, nil
}
