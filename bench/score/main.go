// Command score checks an onduty JSON report against a scenario's expected.yaml.
//
//	expect:                 # every listed finding must be in the report and
//	  - finding: disk-full  # mention at least one keyword (case-insensitive,
//	    keywords: ["/data"] # outside the finding id)
//	exact: true             # any finding not listed is a false positive
//
// The short form `finding:` + `keywords:` is one expect entry. A healthy
// scenario is `expect: []` with `exact: true`.
//
// With -any (used for the blind holdout set, whose finding ids onduty's
// author never saw) an entry is satisfied by ANY finding whose content holds
// one of its keywords; the id is ignored. Under exact, a finding that
// satisfies no entry is a false positive.
//
//	score [-any] <expected.yaml> <report.json>
//
// Exit status: 0 pass, 1 fail, 2 usage/parse error.
package main

import (
	"encoding/json"
	"flag"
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
	anyFinding := flag.Bool("any", false, "match keywords against any finding, ignoring finding ids")
	flag.Parse()
	if flag.NArg() != 2 {
		fmt.Fprintln(os.Stderr, "usage: score [-any] <expected.yaml> <report.json>")
		os.Exit(2)
	}
	exp, rep, err := load(flag.Arg(0), flag.Arg(1))
	if err != nil {
		fmt.Fprintln(os.Stderr, "score:", err)
		os.Exit(2)
	}
	ok, reason := score(exp, rep)
	if *anyFinding {
		ok, reason = scoreAny(exp, rep)
	}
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

// contentOf returns each finding's id and lowercased JSON content without the id.
func contentOf(rep report) (ids, texts []string) {
	for _, f := range rep.Findings {
		id, _ := f["id"].(string)
		g := make(map[string]any, len(f))
		for k, v := range f {
			if k != "id" {
				g[k] = v
			}
		}
		raw, _ := json.Marshal(g)
		ids = append(ids, id)
		texts = append(texts, strings.ToLower(string(raw)))
	}
	return ids, texts
}

// scoreAny matches each expect entry by keyword against every finding,
// ignoring ids. An entry without keywords falls back to its finding id.
func scoreAny(exp expected, rep report) (bool, string) {
	ids, texts := contentOf(rep)
	used := make([]bool, len(ids))
	pass := true
	var parts []string
	for _, w := range exp.Expect {
		hitIdx, hitKw := -1, ""
		for i, text := range texts {
			if len(w.Keywords) == 0 {
				if ids[i] == w.Finding {
					hitIdx = i
				}
			} else {
				for _, kw := range w.Keywords {
					if strings.Contains(text, strings.ToLower(kw)) {
						hitIdx, hitKw = i, kw
						break
					}
				}
			}
			if hitIdx >= 0 {
				break
			}
		}
		// Mark every finding this entry's keywords hit, so a second finding
		// about the same problem is not a false positive.
		for i, text := range texts {
			for _, kw := range w.Keywords {
				if strings.Contains(text, strings.ToLower(kw)) {
					used[i] = true
				}
			}
			if len(w.Keywords) == 0 && ids[i] == w.Finding {
				used[i] = true
			}
		}
		label := w.Finding
		if label == "" {
			label = fmt.Sprint(w.Keywords)
		}
		switch {
		case hitIdx < 0:
			pass = false
			parts = append(parts, fmt.Sprintf("missing %s (no finding mentions any of %v)", label, w.Keywords))
		case hitKw == "":
			parts = append(parts, fmt.Sprintf("found %s", label))
		default:
			parts = append(parts, fmt.Sprintf("found %s in %s (%q)", label, ids[hitIdx], hitKw))
		}
	}
	if exp.Exact {
		var extra []string
		for i, id := range ids {
			if !used[i] {
				extra = append(extra, id)
			}
		}
		sort.Strings(extra)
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
