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

	"github.com/ricmmartins/onduty/internal/config"
	"github.com/ricmmartins/onduty/internal/mask"
	"github.com/ricmmartins/onduty/internal/report"
)

// Provider is an LLM backend.
type Provider interface {
	Name() string
	Model() string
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

// New returns the provider selected in cfg.
func New(cfg config.LLM) (Provider, error) {
	switch cfg.Provider {
	case "", "anthropic":
		if cfg.APIKey == "" {
			return nil, fmt.Errorf("%w: set ANTHROPIC_API_KEY (or run with --no-llm)", ErrNoCredentials)
		}
		a := NewAnthropic(cfg.APIKey, cfg.Model, cfg.MaxTokens)
		if cfg.BaseURL != "" {
			a.BaseURL = strings.TrimRight(cfg.BaseURL, "/") + "/v1/messages"
		}
		return a, nil
	case "openai", "ollama":
		return nil, fmt.Errorf("llm provider %q is planned but not implemented yet", cfg.Provider)
	}
	return nil, fmt.Errorf("unknown llm provider %q (anthropic)", cfg.Provider)
}

// SystemPrompt is the fixed instruction for every provider.
const SystemPrompt = `You are a senior Linux sysadmin on call. You receive the output of onduty, a
read-only diagnostic tool: findings produced by deterministic playbooks, each with
numbered evidence (E1, E2, ...) that is raw command output or file content.

Write a short explanation for the operator of this server:
1. Open with one sentence saying what is wrong overall, most urgent first.
2. Connect findings that are related (for example a full disk that made a
   service crash, or an OOM kill that explains a stopped service), and say
   which is cause and which is effect when the evidence supports it.
3. For each problem give the most likely root cause and the single most useful
   next step.

Rules:
- Every factual claim must cite the evidence it rests on, like [E2] or [E1, E3].
  Use only the evidence ids given. If something is a guess, say "possibly" and
  explain what would confirm it. No evidence, no claim.
- Do not invent facts, versions, file names or numbers that are not in the input.
- Values like <IP_1>, <SECRET_2> are masked on purpose; refer to them as they are.
- Suggest diagnostic commands freely. For anything that changes the system
  (restart, delete, kill, edit config) say what it does and what to check first.
- If there are no findings, say the checks that ran found nothing, and mention
  anything that could not be checked.
- Plain markdown, at most about 250 words. No preamble.`

// Prompt is what will be sent, already masked.
type Prompt struct {
	System     string
	User       string
	MaskReport string // e.g. "2 IP, 1 SECRET"
}

// BuildPrompt renders the report as plain text and masks it. The hostname is
// replaced outright; secrets are always masked; IPs/emails per cfg.
func BuildPrompt(r *report.Report, opts config.Mask) Prompt {
	var b strings.Builder
	fmt.Fprintf(&b, "Host: <HOST> · %s · kernel %s · up %s · %d CPUs\n", r.Host.OS, r.Host.Kernel, r.Host.Uptime, r.Host.CPUs)
	fmt.Fprintf(&b, "Playbooks run: %d. Findings: %d.\n\n", r.Playbooks, len(r.Findings))
	for i, f := range r.Findings {
		fmt.Fprintf(&b, "## Finding %d [%s] %s (%s)\n", i+1, f.Severity, f.Title, f.ID)
		fmt.Fprintf(&b, "What: %s\n", f.Summary)
		for _, d := range f.Details {
			fmt.Fprintf(&b, "  - %s\n", d)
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
		if len(v.Unreadable) > 0 {
			fmt.Fprintf(&b, "  - permission denied: %s\n", strings.Join(v.Unreadable, ", "))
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

var citeRe = regexp.MustCompile(`E(\d+)`)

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
	for _, br := range regexp.MustCompile(`\[[^\]]*\]`).FindAllString(text, -1) {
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
	if c.Note != "" {
		note += " " + c.Note
	}
	if bad := UnknownCitations(text, r); len(bad) > 0 {
		note += fmt.Sprintf(" Warning: the summary cites evidence that does not exist (%s); trust the findings, not those sentences.", strings.Join(bad, ", "))
	}
	return &report.Summary{Provider: p.Name(), Model: c.Model, Text: strings.TrimSpace(text)}, note, nil
}
