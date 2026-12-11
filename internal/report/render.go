package report

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/opsonduty/onduty/internal/playbook"
)

// Format is an output format.
type Format string

// Output formats.
const (
	Terminal Format = "terminal"
	Markdown Format = "markdown"
	JSON     Format = "json"
)

// Render writes r in the given format. color only affects Terminal.
func Render(w io.Writer, r *Report, f Format, color bool) error {
	switch f {
	case JSON:
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	case Markdown:
		_, err := io.WriteString(w, markdown(sanitized(r)))
		return err
	case Terminal:
		_, err := io.WriteString(w, terminal(sanitized(r), color))
		return err
	}
	return fmt.Errorf("unknown format %q", f)
}

func hostLine(r *Report) string {
	return fmt.Sprintf("%s · kernel %s · up %s · %d CPUs · %s",
		r.Host.OS, r.Host.Kernel, r.Host.Uptime, r.Host.CPUs, r.GeneratedAt.Format("2006-01-02 15:04 UTC"))
}

func markdown(r *Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# onduty report: %s\n\n", r.Host.Hostname)
	fmt.Fprintf(&b, "%s\n\n", hostLine(r))
	fmt.Fprintf(&b, "**%s**\n\n", r.headline())
	if r.Summary != nil {
		fmt.Fprintf(&b, "## Summary\n\n%s\n\n_Written by %s (%s) from the masked evidence below._\n\n", strings.TrimSpace(r.Summary.Text), r.Summary.Provider, r.Summary.Model)
	}
	for i, f := range r.Findings {
		fmt.Fprintf(&b, "## %d. [%s] %s\n\n", i+1, strings.ToUpper(string(f.Severity)), f.Title)
		fmt.Fprintf(&b, "**What's wrong:** %s\n\n", f.Summary)
		if len(f.Details) > 0 {
			ds, more := ShownDetails(f.Details)
			for _, d := range ds {
				fmt.Fprintf(&b, "- %s\n", d)
			}
			if more > 0 {
				fmt.Fprintf(&b, "- ... and %d more (all of them: `--format json`)\n", more)
			}
			b.WriteString("\n")
		}
		if f.RootCause != "" {
			fmt.Fprintf(&b, "**Likely root cause:** %s\n\n", f.RootCause)
		}
		if len(f.NextSteps) > 0 {
			b.WriteString("**Suggested next steps** (onduty did not run these):\n\n")
			for j, s := range f.NextSteps {
				fmt.Fprintf(&b, "%d. %s\n", j+1, s)
			}
			b.WriteString("\n")
		}
		b.WriteString("**Evidence:**\n\n")
		for j, e := range f.Evidence {
			if sameSource(f.Evidence, j) {
				fmt.Fprintf(&b, "- **[%s]** (same command)\n\n  ```\n", e.ID)
			} else {
				fmt.Fprintf(&b, "- **[%s]** `%s`\n\n  ```\n", e.ID, e.Source)
			}
			for _, l := range strings.Split(strings.TrimRight(e.Excerpt, "\n"), "\n") {
				fmt.Fprintf(&b, "  %s\n", l)
			}
			b.WriteString("  ```\n\n")
		}
	}
	if v := r.Visibility; v != nil {
		fmt.Fprintf(&b, "## Limited visibility\n\nRan as **%s** (uid %d). Problems in what onduty could not see are not in this report.\n\n", v.User, v.UID)
		for _, l := range v.Limits {
			fmt.Fprintf(&b, "- %s\n", l)
		}
		if len(v.Unreadable) > 0 {
			fmt.Fprintf(&b, "- permission denied: %s\n", strings.Join(visiblePaths(v.Unreadable), ", "))
		}
		b.WriteString("\n")
	}
	b.WriteString("## Collectors\n\n| collector | status | note |\n|---|---|---|\n")
	for _, c := range r.Collectors {
		fmt.Fprintf(&b, "| %s | %s | %s |\n", c.Name, c.Status, strings.ReplaceAll(c.Note, "|", `\|`))
	}
	if r.SummaryNote != "" {
		fmt.Fprintf(&b, "\n_%s_\n", r.SummaryNote)
	}
	return b.String()
}

type palette struct{ bold, dim, red, yellow, blue, green, reset string }

func colors(on bool) palette {
	if !on {
		return palette{}
	}
	return palette{"\033[1m", "\033[2m", "\033[31m", "\033[33m", "\033[34m", "\033[32m", "\033[0m"}
}

func terminal(r *Report, color bool) string {
	p := colors(color)
	sevColor := func(s playbook.Severity) string {
		switch s {
		case playbook.Critical:
			return p.red
		case playbook.Warning:
			return p.yellow
		}
		return p.blue
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%sonduty%s  %s\n%s%s%s\n\n", p.bold, p.reset, r.Host.Hostname, p.dim, hostLine(r), p.reset)
	if len(r.Findings) == 0 {
		fmt.Fprintf(&b, "%s✓ %s%s\n", p.green, r.headline(), p.reset)
	} else {
		fmt.Fprintf(&b, "%s%s%s\n\n", p.bold, r.headline(), p.reset)
	}
	if r.Summary != nil {
		fmt.Fprintf(&b, "%sSummary%s %s(%s)%s\n%s\n\n", p.bold, p.reset, p.dim, r.Summary.Model, p.reset, indent(strings.TrimSpace(r.Summary.Text), "  "))
	}
	for i, f := range r.Findings {
		fmt.Fprintf(&b, "%s%d. %s%-8s%s %s%s\n", p.bold, i+1, sevColor(f.Severity), strings.ToUpper(string(f.Severity)), p.reset+p.bold, f.Title, p.reset)
		fmt.Fprintf(&b, "   %s\n", f.Summary)
		ds, more := ShownDetails(f.Details)
		for _, d := range ds {
			fmt.Fprintf(&b, "     - %s\n", d)
		}
		if more > 0 {
			fmt.Fprintf(&b, "     ... and %d more (all of them: --format json)\n", more)
		}
		if f.RootCause != "" {
			fmt.Fprintf(&b, "\n   %sLikely root cause%s\n%s\n", p.bold, p.reset, indent(f.RootCause, "   "))
		}
		if len(f.NextSteps) > 0 {
			fmt.Fprintf(&b, "\n   %sNext steps%s %s(suggestions; nothing was run)%s\n", p.bold, p.reset, p.dim, p.reset)
			for j, s := range f.NextSteps {
				fmt.Fprintf(&b, "   %d) %s\n", j+1, s)
			}
		}
		fmt.Fprintf(&b, "\n   %sEvidence%s\n", p.bold, p.reset)
		for j, e := range f.Evidence {
			src := e.Source
			if sameSource(f.Evidence, j) {
				src = "(same command)"
			}
			fmt.Fprintf(&b, "   [%s] %s%s%s\n%s%s%s\n", e.ID, p.dim, src, p.reset, p.dim, indent(strings.TrimRight(e.Excerpt, "\n"), "        "), p.reset)
		}
		b.WriteString("\n")
	}
	var skipped []string
	for _, c := range r.Collectors {
		if c.Status != "ok" {
			skipped = append(skipped, fmt.Sprintf("%s (%s)", c.Name, c.Note))
		}
	}
	if len(skipped) > 0 {
		fmt.Fprintf(&b, "%sNot checked: %s%s\n", p.dim, strings.Join(skipped, "; "), p.reset)
	}
	if v := r.Visibility; v != nil {
		fmt.Fprintf(&b, "%sLimited visibility%s %s(ran as %s, uid %d; problems in what onduty could not see are not reported)%s\n", p.yellow, p.reset, p.dim, v.User, v.UID, p.reset)
		for _, l := range v.Limits {
			fmt.Fprintf(&b, "  - %s\n", l)
		}
		if len(v.Unreadable) > 0 {
			fmt.Fprintf(&b, "  - permission denied: %s\n", strings.Join(visiblePaths(v.Unreadable), ", "))
		}
	}
	if r.SummaryNote != "" {
		fmt.Fprintf(&b, "%s%s%s\n", p.dim, r.SummaryNote, p.reset)
	}
	return b.String()
}

// sameSource says evidence j came from the same command as the entry
// before it (one per container or process, all from one kernel log read):
// the command is printed once.
func sameSource(es []Evidence, j int) bool {
	return j > 0 && es[j].Source == es[j-1].Source
}

// visiblePaths caps a long path list for human output (JSON keeps all).
// MaxDetails is how many of a finding's detail lines (after the summary's
// own) the terminal and markdown reports (and the LLM prompt) show; JSON
// keeps them all.
const MaxDetails = 5

// ShownDetails returns the detail lines to show under a finding's summary
// and how many more there are. The first detail is the worst record's,
// which the summary already says, so it is left out; then at most
// MaxDetails lines.
func ShownDetails(ds []string) (shown []string, more int) {
	if len(ds) > 0 {
		ds = ds[1:]
	}
	if len(ds) <= MaxDetails {
		return ds, 0
	}
	return ds[:MaxDetails], len(ds) - MaxDetails
}

func visiblePaths(ps []string) []string {
	const max = 12
	if len(ps) <= max {
		return ps
	}
	return append(append([]string{}, ps[:max]...), fmt.Sprintf("and %d more", len(ps)-max))
}

func indent(s, pre string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = pre + l
	}
	return strings.Join(lines, "\n")
}
