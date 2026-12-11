package report

import (
	"fmt"
	"strings"
)

// cleanText makes collected text safe to print on a terminal. Command lines,
// log lines and certificate names come from other users (or remote
// clients), so they may carry escape sequences that would rewrite or hide
// the report an admin reads as root. Every control character except newline
// and tab, C0 and C1 alike, is shown as a visible \xNN instead.
func cleanText(s string) string {
	if !strings.ContainsFunc(s, isUnsafe) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if isUnsafe(r) {
			fmt.Fprintf(&b, `\x%02x`, r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isUnsafe(r rune) bool {
	return (r < 0x20 && r != '\n' && r != '\t') || (r >= 0x7f && r <= 0x9f)
}

func cleanAll(ss []string) []string {
	if ss == nil {
		return nil
	}
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = cleanText(s)
	}
	return out
}

// sanitized returns a copy of r with every string cleaned for terminal and
// markdown output. JSON needs no cleaning: the encoder escapes controls.
func sanitized(r *Report) *Report {
	c := *r
	c.Host = Host{Hostname: cleanText(r.Host.Hostname), OS: cleanText(r.Host.OS), Kernel: cleanText(r.Host.Kernel), Uptime: cleanText(r.Host.Uptime), CPUs: r.Host.CPUs}
	if r.Summary != nil {
		s := *r.Summary
		s.Text, s.Model, s.Provider = cleanText(s.Text), cleanText(s.Model), cleanText(s.Provider)
		c.Summary = &s
	}
	c.SummaryNote = cleanText(r.SummaryNote)
	c.Findings = make([]Finding, len(r.Findings))
	for i, f := range r.Findings {
		f.Title, f.Summary, f.RootCause = cleanText(f.Title), cleanText(f.Summary), cleanText(f.RootCause)
		f.Details, f.NextSteps = cleanAll(f.Details), cleanAll(f.NextSteps)
		ev := make([]Evidence, len(f.Evidence))
		for j, e := range f.Evidence {
			ev[j] = Evidence{ID: e.ID, Source: cleanText(e.Source), Excerpt: cleanText(e.Excerpt), Brief: cleanText(e.Brief)}
		}
		f.Evidence = ev
		c.Findings[i] = f
	}
	if r.Visibility != nil {
		v := *r.Visibility
		v.User, v.Unreadable, v.Limits = cleanText(v.User), cleanAll(v.Unreadable), cleanAll(v.Limits)
		c.Visibility = &v
	}
	c.Collectors = make([]CollectorStatus, len(r.Collectors))
	for i, s := range r.Collectors {
		s.Note = cleanText(s.Note)
		c.Collectors[i] = s
	}
	return &c
}
