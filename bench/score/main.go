// Command score checks an onduty JSON report against a scenario's expected.yaml.
//
// A scenario is "found" when the report contains a finding whose id equals
// expected.finding and whose content mentions at least one of the keywords
// (case-insensitive) outside its id. Exit status: 0 found, 1 not found, 2 usage/parse error.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

type expected struct {
	Finding  string   `yaml:"finding"`
	Keywords []string `yaml:"keywords"`
}

type report struct {
	Findings []map[string]any `json:"findings"`
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: score <expected.yaml> <report.json>")
		os.Exit(2)
	}
	found, reason, err := score(os.Args[1], os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, "score:", err)
		os.Exit(2)
	}
	fmt.Println(reason)
	if !found {
		os.Exit(1)
	}
}

func score(expPath, reportPath string) (bool, string, error) {
	var exp expected
	b, err := os.ReadFile(expPath)
	if err != nil {
		return false, "", err
	}
	if err := yaml.Unmarshal(b, &exp); err != nil {
		return false, "", fmt.Errorf("%s: %w", expPath, err)
	}
	if exp.Finding == "" {
		return false, "", fmt.Errorf("%s: missing 'finding'", expPath)
	}

	var rep report
	b, err = os.ReadFile(reportPath)
	if err != nil {
		return false, "", err
	}
	if err := json.Unmarshal(b, &rep); err != nil {
		return false, "", fmt.Errorf("%s: not a JSON report: %w", reportPath, err)
	}

	var ids []string
	for _, f := range rep.Findings {
		id, _ := f["id"].(string)
		ids = append(ids, id)
		if id != exp.Finding {
			continue
		}
		delete(f, "id") // keywords must match content, not the finding id
		raw, _ := json.Marshal(f)
		text := strings.ToLower(string(raw))
		if len(exp.Keywords) == 0 {
			return true, "found " + id, nil
		}
		for _, kw := range exp.Keywords {
			if strings.Contains(text, strings.ToLower(kw)) {
				return true, fmt.Sprintf("found %s (keyword %q)", id, kw), nil
			}
		}
		return false, fmt.Sprintf("finding %s present but no keyword of %v", id, exp.Keywords), nil
	}
	return false, fmt.Sprintf("finding %s missing (got %v)", exp.Finding, ids), nil
}
