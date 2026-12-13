// Package playbook loads declarative YAML playbooks and evaluates them
// against collected facts. Playbooks are deterministic: they find evidence;
// the LLM (optional) only explains and connects what they found.
package playbook

import (
	"bytes"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
	"text/template"

	"gopkg.in/yaml.v3"

	"github.com/opsonduty/onduty/internal/collect"
)

// Severity of a finding.
type Severity string

// Severities, most severe first.
const (
	Critical Severity = "critical"
	Warning  Severity = "warning"
	Info     Severity = "info"
)

func (s Severity) rank() int {
	switch s {
	case Critical:
		return 0
	case Warning:
		return 1
	}
	return 2
}

// Playbook is one YAML file in playbooks/.
type Playbook struct {
	ID       string   `yaml:"id"`
	Title    string   `yaml:"title"`
	Severity Severity `yaml:"severity"`
	Fact     string   `yaml:"fact"`
	// A record matches when every `when` condition holds and, if `any` is
	// non-empty, at least one `any` condition holds.
	When []string `yaml:"when"`
	Any  []string `yaml:"any"`
	// CriticalIf escalates the finding to critical when any matched record satisfies one of these.
	CriticalIf []string `yaml:"critical_if"`
	// OrderBy picks the worst record first: "field" ascending or "-field" descending.
	OrderBy string `yaml:"order_by"`
	Finding string `yaml:"finding"`
	// Detail, if set, is the line each matched record gets in Details
	// (default: its finding).
	Detail    string   `yaml:"detail"`
	RootCause string   `yaml:"root_cause"`
	NextSteps []string `yaml:"next_steps"`

	when, any, critIf []cond
	tFinding, tRoot   *template.Template
	tDetail           *template.Template
	tSteps            []*template.Template
}

// Finding is what a playbook reports. Every finding carries the evidence
// of the records that triggered it.
type Finding struct {
	ID        string             `json:"id"`
	Title     string             `json:"title"`
	Severity  Severity           `json:"severity"`
	Summary   string             `json:"summary"`
	Details   []string           `json:"details,omitempty"` // one line per matched record (when more than one)
	RootCause string             `json:"root_cause"`
	NextSteps []string           `json:"next_steps"`
	Evidence  []collect.Evidence `json:"evidence"`
}

// maxRecords bounds how many matched records give their evidence to one
// finding. Every matched record still gets a line in Details (the terminal
// and markdown reports show the first few and say how many more).
const maxRecords = 5

// Load parses and validates every *.yaml file in fsys.
func Load(fsys fs.FS) ([]*Playbook, error) {
	names, err := fs.Glob(fsys, "*.yaml")
	if err != nil {
		return nil, err
	}
	var out []*Playbook
	seen := map[string]string{}
	for _, n := range names {
		b, err := fs.ReadFile(fsys, n)
		if err != nil {
			return nil, err
		}
		pb, err := Parse(b)
		if err != nil {
			return nil, fmt.Errorf("playbook %s: %w", n, err)
		}
		if prev, dup := seen[pb.ID]; dup {
			return nil, fmt.Errorf("playbook %s: duplicate id %q (also in %s)", n, pb.ID, prev)
		}
		if want := strings.TrimSuffix(path.Base(n), ".yaml"); want != pb.ID {
			return nil, fmt.Errorf("playbook %s: id %q must match the file name", n, pb.ID)
		}
		seen[pb.ID] = n
		out = append(out, pb)
	}
	return out, nil
}

// Parse parses and validates one playbook.
func Parse(b []byte) (*Playbook, error) {
	var pb Playbook
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&pb); err != nil {
		return nil, err
	}
	switch {
	case pb.ID == "":
		return nil, fmt.Errorf("missing id")
	case pb.Title == "":
		return nil, fmt.Errorf("missing title")
	case pb.Fact == "":
		return nil, fmt.Errorf("missing fact")
	case pb.Finding == "":
		return nil, fmt.Errorf("missing finding")
	case len(pb.When) == 0 && len(pb.Any) == 0:
		return nil, fmt.Errorf("needs at least one condition in when or any")
	}
	switch pb.Severity {
	case Critical, Warning, Info:
	default:
		return nil, fmt.Errorf("severity must be critical, warning or info, got %q", pb.Severity)
	}
	var err error
	if pb.when, err = parseConds(pb.When); err != nil {
		return nil, err
	}
	if pb.any, err = parseConds(pb.Any); err != nil {
		return nil, err
	}
	if pb.critIf, err = parseConds(pb.CriticalIf); err != nil {
		return nil, err
	}
	if pb.tFinding, err = parseTmpl("finding", pb.Finding); err != nil {
		return nil, err
	}
	if pb.tRoot, err = parseTmpl("root_cause", pb.RootCause); err != nil {
		return nil, err
	}
	pb.tDetail = pb.tFinding
	if pb.Detail != "" {
		if pb.tDetail, err = parseTmpl("detail", pb.Detail); err != nil {
			return nil, err
		}
	}
	for i, s := range pb.NextSteps {
		t, err := parseTmpl(fmt.Sprintf("next_steps[%d]", i), s)
		if err != nil {
			return nil, err
		}
		pb.tSteps = append(pb.tSteps, t)
	}
	return &pb, nil
}

func parseConds(ss []string) ([]cond, error) {
	var out []cond
	for _, s := range ss {
		c, err := parseCond(s)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func parseTmpl(name, s string) (*template.Template, error) {
	t, err := template.New(name).Option("missingkey=zero").Parse(s)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return t, nil
}

func render(t *template.Template, fields map[string]any) string {
	if t == nil {
		return ""
	}
	var b strings.Builder
	if err := t.Execute(&b, fields); err != nil {
		return fmt.Sprintf("(template error: %v)", err)
	}
	return strings.TrimSpace(strings.ReplaceAll(b.String(), "<no value>", ""))
}

func (pb *Playbook) matches(fields map[string]any) bool {
	for _, c := range pb.when {
		if !c.eval(fields) {
			return false
		}
	}
	if len(pb.any) == 0 {
		return true
	}
	for _, c := range pb.any {
		if c.eval(fields) {
			return true
		}
	}
	return false
}

func (pb *Playbook) sortRecords(recs []collect.Record) {
	if pb.OrderBy == "" {
		return
	}
	field, desc := strings.TrimPrefix(pb.OrderBy, "-"), strings.HasPrefix(pb.OrderBy, "-")
	sort.SliceStable(recs, func(i, j int) bool {
		a, _ := toFloat(recs[i].Fields[field])
		b, _ := toFloat(recs[j].Fields[field])
		if desc {
			return a > b
		}
		return a < b
	})
}

// Evaluate runs one playbook. It returns nil when nothing matched or the
// fact was not collected successfully.
func (pb *Playbook) Evaluate(facts collect.Facts) *Finding {
	fact, ok := facts[pb.Fact]
	if !ok || fact.Status != collect.StatusOK {
		return nil
	}
	var matched []collect.Record
	for _, r := range fact.Records {
		if pb.matches(r.Fields) {
			matched = append(matched, r)
		}
	}
	if len(matched) == 0 {
		return nil
	}
	pb.sortRecords(matched)
	worst := matched[0].Fields
	f := &Finding{
		ID: pb.ID, Title: pb.Title, Severity: pb.Severity,
		Summary:   render(pb.tFinding, worst),
		RootCause: render(pb.tRoot, worst),
		NextSteps: []string{},
		Evidence:  []collect.Evidence{},
	}
	for _, t := range pb.tSteps {
		if s := render(t, worst); s != "" {
			f.NextSteps = append(f.NextSteps, s)
		}
	}
	for i, r := range matched {
		if len(matched) > 1 {
			f.Details = append(f.Details, render(pb.tDetail, r.Fields))
		}
		if i < maxRecords {
			f.Evidence = append(f.Evidence, r.Evidence...)
		}
		for _, c := range pb.critIf {
			if c.eval(r.Fields) {
				f.Severity = Critical
			}
		}
	}
	return f
}

// EvaluateAll runs every playbook and returns findings, most severe first.
func EvaluateAll(pbs []*Playbook, facts collect.Facts) []*Finding {
	var out []*Finding
	for _, pb := range pbs {
		if f := pb.Evaluate(facts); f != nil {
			out = append(out, f)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Severity.rank() < out[j].Severity.rank() })
	return out
}

// Miss explains, for each record of the playbook's fact, why it did not
// match: the fields its conditions read, and the gate that blocked it (a
// `when` condition that failed, or every `any` condition failing). It
// reuses the playbook's own conditions, so it cannot drift from the rule.
// nil when the fact is missing or not OK, or when some record matches.
func (pb *Playbook) Miss(facts collect.Facts) []map[string]any {
	fact, ok := facts[pb.Fact]
	if !ok || fact.Status != collect.StatusOK {
		return nil
	}
	var out []map[string]any
	for _, r := range fact.Records {
		if pb.matches(r.Fields) {
			return nil
		}
		m := map[string]any{}
		for _, c := range append(append([]cond{}, pb.when...), pb.any...) {
			m[c.field] = r.Fields[c.field]
		}
		if s, ok := r.Fields["scope"]; ok {
			m["scope"] = s
		}
		blocked := ""
		for _, c := range pb.when {
			if !c.eval(r.Fields) {
				blocked = fmt.Sprintf("when: %s (is %v)", strings.TrimSpace(c.src), r.Fields[c.field])
				break
			}
		}
		if blocked == "" && len(pb.any) > 0 {
			var parts []string
			for _, c := range pb.any {
				parts = append(parts, fmt.Sprintf("%s (is %v)", strings.TrimSpace(c.src), r.Fields[c.field]))
			}
			blocked = "none of: " + strings.Join(parts, ", ")
		}
		m["blocked_by"] = blocked
		out = append(out, m)
	}
	return out
}
