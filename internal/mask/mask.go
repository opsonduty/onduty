// Package mask removes secrets and personal data from text before it is
// sent to an LLM. Secrets are always masked; emails and IPs are optional.
//
// Placeholders are stable within one Masker (the same IP always becomes
// <IP_1>), so the model can still correlate repeated values.
package mask

import (
	"fmt"
	"net"
	"regexp"
	"sort"
	"strings"
)

// Options selects the optional categories.
type Options struct {
	IPs    bool
	Emails bool
}

// Masker masks text and remembers what it replaced.
type Masker struct {
	opts   Options
	seen   map[string]string // original -> placeholder
	counts map[string]int    // kind -> n
}

// New returns a Masker.
func New(o Options) *Masker {
	return &Masker{opts: o, seen: map[string]string{}, counts: map[string]int{}}
}

func (m *Masker) placeholder(kind, original string) string {
	key := kind + "\x00" + original
	if p, ok := m.seen[key]; ok {
		return p
	}
	m.counts[kind]++
	p := fmt.Sprintf("<%s_%d>", kind, m.counts[kind])
	m.seen[key] = p
	return p
}

// Counts reports how many distinct values were masked, per kind.
func (m *Masker) Counts() map[string]int {
	out := make(map[string]int, len(m.counts))
	for k, v := range m.counts {
		out[k] = v
	}
	return out
}

// Summary is a one-line description such as "2 IP, 1 SECRET".
func (m *Masker) Summary() string {
	if len(m.counts) == 0 {
		return "nothing"
	}
	var parts []string
	for k, v := range m.counts {
		parts = append(parts, fmt.Sprintf("%d %s", v, k))
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

// secretNames are key/flag names whose value is a secret. Shared by the
// key=value and the --flag value rules, so the two cannot drift apart.
const secretNames = `passw(?:or)?d|passwd|pwd|secret|token|api[_-]?key|apikey|access[_-]?key|private[_-]?key|credentials?|auth[_-]?key|requirepass|masterauth`

var (
	privateKeyRe = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(-----END [A-Z0-9 ]*PRIVATE KEY-----|\z)`)
	// scheme://user:password@host -> keep user, mask password.
	urlCredRe = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^:/\s@]*:)([^@\s/]+)@`)
	// Authorization headers.
	authHeaderRe = regexp.MustCompile(`(?i)\b(bearer|basic|token)\s+([A-Za-z0-9._~+/=-]{8,})`)
	// Well-known token formats.
	tokenRes = []*regexp.Regexp{
		regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),                                   // AWS access key id
		regexp.MustCompile(`\bsk-(?:ant-|proj-)?[A-Za-z0-9_-]{20,}`),                          // Anthropic / OpenAI
		regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}\b`),                                  // GitHub
		regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{40,}\b`),                                // GitHub fine-grained
		regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`),                                  // Slack
		regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`),                                      // GitLab
		regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),                                       // Google API key
		regexp.MustCompile(`\b[rs]k_(?:live|test)_[0-9A-Za-z]{16,}\b`),                        // Stripe
		regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), // JWT
	}
	// key=value / key: value where the key names a secret.
	kvSecretRe = regexp.MustCompile(`(?i)\b([A-Za-z0-9_.-]*(?:` + secretNames + `)[A-Za-z0-9_.-]*)(["']?\s*[=:]\s*)("[^"]*"|'[^']*'|[^\s,;&"']+)`)
	// "--secret-key value" style CLI flags: the flag holds a secret name as a
	// whole word ("--secret-key", "--api_key", "--requirepass"), so
	// "--bypass" or "--passive" do not match. The value is the next word.
	flagSecretRe = regexp.MustCompile(`(?i)(--?(?:[A-Za-z0-9]+[_-])*(?:` + secretNames + `|pass|auth)(?:[_-][A-Za-z0-9]+)*\s+)([^\s-][^\s]*)`)
	// Redis-style config/CLI directives with a space before the value.
	directiveSecretRe = regexp.MustCompile(`(?im)(^\s*(?:requirepass|masterauth)\s+)(\S+)`)
	// mysql -pSECRET (no space).
	mysqlPassRe = regexp.MustCompile(`(\bmysql(?:dump|admin)?\b[^\n]*?\s-p)([^\s]+)`)
	emailRe     = regexp.MustCompile(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b`)
	ipv4Re      = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	ipv6CandRe  = regexp.MustCompile(`[0-9A-Fa-f:]*:[0-9A-Fa-f:]*:[0-9A-Fa-f:.]*`)
)

// Mask returns s with secrets (and, per Options, emails and IPs) replaced.
func (m *Masker) Mask(s string) string {
	s = privateKeyRe.ReplaceAllStringFunc(s, func(k string) string { return m.placeholder("PRIVATE_KEY", k) })
	s = urlCredRe.ReplaceAllStringFunc(s, func(x string) string {
		g := urlCredRe.FindStringSubmatch(x)
		return g[1] + m.placeholder("SECRET", g[2]) + "@"
	})
	for _, re := range tokenRes {
		s = re.ReplaceAllStringFunc(s, func(t string) string { return m.placeholder("TOKEN", t) })
	}
	s = authHeaderRe.ReplaceAllStringFunc(s, func(x string) string {
		g := authHeaderRe.FindStringSubmatch(x)
		if isPlaceholder(g[2]) {
			return x
		}
		return g[1] + " " + m.placeholder("TOKEN", g[2])
	})
	s = kvSecretRe.ReplaceAllStringFunc(s, func(x string) string {
		g := kvSecretRe.FindStringSubmatch(x)
		v := strings.Trim(g[3], `"'`)
		if v == "" || isPlaceholder(v) {
			return x
		}
		return g[1] + g[2] + m.placeholder("SECRET", v)
	})
	s = flagSecretRe.ReplaceAllStringFunc(s, func(x string) string {
		g := flagSecretRe.FindStringSubmatch(x)
		if isPlaceholder(g[2]) {
			return x
		}
		return g[1] + m.placeholder("SECRET", g[2])
	})
	s = directiveSecretRe.ReplaceAllStringFunc(s, func(x string) string {
		g := directiveSecretRe.FindStringSubmatch(x)
		if isPlaceholder(g[2]) {
			return x
		}
		return g[1] + m.placeholder("SECRET", g[2])
	})
	s = mysqlPassRe.ReplaceAllStringFunc(s, func(x string) string {
		g := mysqlPassRe.FindStringSubmatch(x)
		return g[1] + m.placeholder("SECRET", g[2])
	})
	if m.opts.Emails {
		s = emailRe.ReplaceAllStringFunc(s, func(e string) string { return m.placeholder("EMAIL", strings.ToLower(e)) })
	}
	if m.opts.IPs {
		s = ipv4Re.ReplaceAllStringFunc(s, func(ip string) string {
			p := net.ParseIP(ip)
			if p == nil || p.IsLoopback() || p.IsUnspecified() {
				return ip // not an IP (e.g. 999.1.1.1) or carries no identity
			}
			return m.placeholder("IP", ip)
		})
		s = ipv6CandRe.ReplaceAllStringFunc(s, func(c string) string {
			// Real IPv6 has "::" or 7 colons; this keeps 20:08:48 timestamps intact.
			if !strings.Contains(c, "::") && strings.Count(c, ":") < 7 {
				return c
			}
			p := net.ParseIP(strings.Trim(c, ":.")) // tolerate trailing punctuation
			if p == nil || p.To4() != nil || p.IsLoopback() || p.IsUnspecified() {
				return c
			}
			return m.placeholder("IP", c)
		})
	}
	return s
}

func isPlaceholder(s string) bool {
	return strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">")
}
