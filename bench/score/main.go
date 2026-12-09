// Command score checks an onduty JSON report against a scenario's expected.yaml.
//
//	expect:                 # every listed finding must be in the report and
//	  - finding: disk-full  # mention at least one keyword (case-insensitive,
//	    keywords: ["/data"] # outside the finding id)
//	exact: true             # any finding not listed is a false positive
//
// The short form `finding:` + `keywords:` is one expect entry. A healthy
// scenario is `expect: []` with `exact: true`.
// Exit status: 0 pass, 1 fail, 2 usage/parse error.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type want struct {
	Finding  string   `yaml:"finding"`
	Keywords []string `yaml:"keywords"`
}

type expected struct {
	want   `yaml:",inline"`
	Expect []want `yaml:"expect"`
	Exact  bool   `yaml:"exact"`
}

type report struct {
	Findings []map[string]any `json:"findings"`
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: score <expected.yaml> <report.json>")
		os.Exit(2)
	}
	exp, rep, err := load(os.Args[1], os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, "score:", err)
		os.Exit(2)
	}
	ok, reason := score(exp, rep)
	fmt.Println(reason)
	if !ok {
		os.Exit(1)
	}
}

func load(expPath, reportPath string) (expected, report, error) {
	var exp expected
	var rep report
	b, err := os.ReadFile(expPath)
	if err != nil {
		return exp, rep, err
	}
	if err := yaml.Unmarshal(b, &exp); err != nil {
		return exp, rep, fmt.Errorf("%s: %w", expPath, err)
	}
	if exp.Finding != "" {
		exp.Expect = append(exp.Expect, exp.want)
	}
	if len(exp.Expect) == 0 && !exp.Exact {
		return exp, rep, fmt.Errorf("%s: expects nothing and is not exact: it can never fail", expPath)
	}
	b, err = os.ReadFile(reportPath)
	if err != nil {
		return exp, rep, err
	}
	if err := json.Unmarshal(b, &rep); err != nil {
		return exp, rep, fmt.Errorf("%s: not a JSON report: %w", reportPath, err)
	}
	return exp, rep, nil
}

func score(exp expected, rep report) (bool, string) {
	byID := map[string]string{} // id -> lowercased content (id removed)
	var ids []string
	for _, f := range rep.Findings {
		id, _ := f["id"].(string)
		delete(f, "id") // keywords must match content, not the id
		raw, _ := json.Marshal(f)
		byID[id] = strings.ToLower(string(raw))
		ids = append(ids, id)
	}
	sort.Strings(ids)

	pass := true
	var parts []string
	listed := map[string]bool{}
	for _, w := range exp.Expect {
		listed[w.Finding] = true
		text, present := byID[w.Finding]
		switch {
		case !present:
			pass = false
			parts = append(parts, "missing "+w.Finding)
		case len(w.Keywords) == 0:
			parts = append(parts, "found "+w.Finding)
		default:
			hit := ""
			for _, kw := range w.Keywords {
				if strings.Contains(text, strings.ToLower(kw)) {
					hit = kw
					break
				}
			}
			if hit == "" {
				pass = false
				parts = append(parts, fmt.Sprintf("%s without any keyword of %v", w.Finding, w.Keywords))
			} else {
				parts = append(parts, fmt.Sprintf("found %s (%q)", w.Finding, hit))
			}
		}
	}
	if exp.Exact {
		var extra []string
		for _, id := range ids {
			if !listed[id] {
				extra = append(extra, id)
			}
		}
		if len(extra) > 0 {
			pass = false
			parts = append(parts, "false positive: "+strings.Join(extra, ", "))
		}
	}
	if len(exp.Expect) == 0 && pass {
		parts = append(parts, "no findings, as expected")
	}
	return pass, strings.Join(parts, "; ")
}
