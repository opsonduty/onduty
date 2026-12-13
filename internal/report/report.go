// Package report turns findings into a report and renders it as terminal
// text, markdown or JSON.
package report

import (
	"fmt"
	"time"

	"github.com/opsonduty/onduty/internal/collect"
	"github.com/opsonduty/onduty/internal/playbook"
)

// Evidence is collected output with a stable id (E1, E2, ...) that the
// summary can cite.
type Evidence struct {
	ID      string `json:"id"`
	Source  string `json:"source"`
	Excerpt string `json:"excerpt"`
	// Brief is the short form the terminal and markdown reports show
	// (see collect.Evidence.Brief); JSON keeps only the full Excerpt.
	Brief string `json:"-"`
}

// shown is the excerpt as a human report prints it.
func (e Evidence) shown() string {
	if e.Brief != "" {
		return e.Brief
	}
	return e.Excerpt
}

// Finding is a playbook finding with numbered evidence.
type Finding struct {
	ID        string            `json:"id"`
	Title     string            `json:"title"`
	Severity  playbook.Severity `json:"severity"`
	Summary   string            `json:"summary"`
	Details   []string          `json:"details,omitempty"`
	RootCause string            `json:"root_cause"`
	NextSteps []string          `json:"next_steps"`
	Evidence  []Evidence        `json:"evidence"`
}

// Host identifies the machine.
type Host struct {
	Hostname string `json:"hostname"`
	OS       string `json:"os"`
	Kernel   string `json:"kernel"`
	Uptime   string `json:"uptime"`
	CPUs     int    `json:"cpus"`
}

// CollectorStatus records whether each collector could run.
type CollectorStatus struct {
	Name   string         `json:"name"`
	Status collect.Status `json:"status"`
	Note   string         `json:"note,omitempty"`
}

// Visibility says what onduty could not see on this run (usually because
// it was not run as root). Omitted when there were no blind spots.
type Visibility struct {
	User       string   `json:"user"`
	UID        int      `json:"uid"`
	Unreadable []string `json:"unreadable,omitempty"` // permission denied
	Limits     []string `json:"limits,omitempty"`     // partial views
}

// Summary is the optional LLM-written explanation.
type Summary struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Text     string `json:"text"`
}

// Report is the full output of `onduty diagnose`.
type Report struct {
	Tool        string            `json:"tool"`
	Version     string            `json:"version"`
	GeneratedAt time.Time         `json:"generated_at"`
	Host        Host              `json:"host"`
	Findings    []Finding         `json:"findings"`
	Summary     *Summary          `json:"summary,omitempty"`
	SummaryNote string            `json:"summary_note,omitempty"` // why there is no summary
	Playbooks   int               `json:"playbooks_run"`
	Visibility  *Visibility       `json:"visibility,omitempty"`
	Collectors  []CollectorStatus `json:"collectors"`
	// Debug holds what a playbook measured when it did not fire, so a miss
	// explains itself (JSON only; never rendered, never sent to an LLM).
	Debug map[string]any `json:"debug,omitempty"`
}

// Build assembles a report.
func Build(version string, now time.Time, facts collect.Facts, nPlaybooks int, findings []*playbook.Finding) *Report {
	r := &Report{
		Tool: "onduty", Version: version, GeneratedAt: now.UTC(),
		Findings: []Finding{}, Playbooks: nPlaybooks, Collectors: []CollectorStatus{},
	}
	if h, ok := facts["host"]; ok && len(h.Records) > 0 {
		f := h.Records[0].Fields
		r.Host = Host{
			Hostname: fmt.Sprint(f["hostname"]), OS: fmt.Sprint(f["os"]),
			Kernel: fmt.Sprint(f["kernel"]), Uptime: fmt.Sprint(f["uptime_h"]),
		}
		if n, ok := f["ncpu"].(int); ok {
			r.Host.CPUs = n
		}
	}
	n := 0
	for _, pf := range findings {
		f := Finding{
			ID: pf.ID, Title: pf.Title, Severity: pf.Severity, Summary: pf.Summary,
			Details: pf.Details, RootCause: pf.RootCause, NextSteps: pf.NextSteps, Evidence: []Evidence{},
		}
		for _, e := range pf.Evidence {
			n++
			f.Evidence = append(f.Evidence, Evidence{ID: fmt.Sprintf("E%d", n), Source: e.Source, Excerpt: e.Excerpt, Brief: e.Brief})
		}
		r.Findings = append(r.Findings, f)
	}
	for _, name := range facts.Names() {
		fa := facts[name]
		r.Collectors = append(r.Collectors, CollectorStatus{Name: name, Status: fa.Status, Note: fa.Note})
	}
	return r
}

// Counts returns the number of findings by severity.
func (r *Report) Counts() (critical, warning, info int) {
	for _, f := range r.Findings {
		switch f.Severity {
		case playbook.Critical:
			critical++
		case playbook.Warning:
			warning++
		default:
			info++
		}
	}
	return
}

func (r *Report) headline() string {
	c, w, i := r.Counts()
	total := c + w + i
	if total == 0 {
		return fmt.Sprintf("No problems found (%d playbooks checked).", r.Playbooks)
	}
	s := "problem"
	if total > 1 {
		s += "s"
	}
	return fmt.Sprintf("%d %s found: %d critical, %d warning, %d info.", total, s, c, w, i)
}
